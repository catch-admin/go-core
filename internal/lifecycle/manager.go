// Package lifecycle owns the persistent on/off state of registered plugins.
package lifecycle

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"go.catchadmin.com/catchadmin/plugin"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/lang"
)

// Status describes a registered plugin at the time of a List call.
type Status struct {
	ID          string
	Enabled     bool
	Restriction *plugin.ConflictError
}

type Manager struct {
	catalog    *plugin.Catalog
	ids        []string
	requires   map[string][]string
	dependents map[string][]string
}

func New(catalog *plugin.Catalog) *Manager {
	ids := catalog.IDs()
	m := &Manager{
		catalog:    catalog,
		ids:        ids,
		requires:   make(map[string][]string, len(ids)),
		dependents: make(map[string][]string, len(ids)),
	}
	for _, id := range ids {
		// The catalog puts dependencies first, so their transitive requirements are already known.
		seen := make(map[string]bool)
		for _, dep := range catalog.Dependencies(id) {
			seen[dep] = true
			for _, indirect := range m.requires[dep] {
				seen[indirect] = true
			}
		}
		m.requires[id] = slices.Sorted(maps.Keys(seen))
	}
	slices.Sort(m.ids)
	for _, id := range m.ids {
		for _, dep := range m.requires[id] {
			m.dependents[dep] = append(m.dependents[dep], id)
		}
	}
	return m
}

func (m *Manager) Catalog() *plugin.Catalog { return m.catalog }

func (m *Manager) Enabled(ctx context.Context, id string) (bool, error) {
	required, ok := m.requires[id]
	if !ok {
		return false, fmt.Errorf("catchadmin: %w %q", plugin.ErrUnknown, id)
	}
	ids := append(slices.Clone(required), id)
	count, err := db.Table(stateTable).WhereIn("plugin_id", ids).Count(db.Writer(ctx))
	return count == len(ids), err
}

func (m *Manager) List(ctx context.Context) ([]Status, error) {
	active, err := m.Active(ctx)
	if err != nil {
		return nil, err
	}
	states := make([]Status, 0, len(m.ids))
	for _, id := range m.ids {
		status := Status{ID: id, Enabled: active[id]}
		if status.Enabled {
			status.Restriction = m.disableConflict(id, active)
		} else {
			status.Restriction = m.enableConflict(id, active, nil)
		}
		states = append(states, status)
	}
	return states, nil
}

type requestState struct{ manager *Manager }

// ForRequest reads the markers once for the request's middleware and handler.
func (m *Manager) ForRequest(ctx context.Context, id string) (context.Context, bool, error) {
	state, err := m.load(ctx)
	if err != nil || !state[id] {
		return ctx, false, err
	}
	return context.WithValue(ctx, requestState{m}, state), true, nil
}

func (m *Manager) Active(ctx context.Context) (map[string]bool, error) {
	if state, ok := ctx.Value(requestState{m}).(map[string]bool); ok {
		return state, nil
	}
	return m.load(ctx)
}

// Presence records the stored marker, while the value includes dependency checks.
func (m *Manager) load(ctx context.Context) (map[string]bool, error) {
	if len(m.ids) == 0 {
		return nil, nil
	}
	active, err := enabledPlugins(ctx)
	if err != nil {
		return nil, err
	}
	for id := range active {
		deps, known := m.requires[id]
		if !known || slices.ContainsFunc(deps, func(dep string) bool { return !active[dep] }) {
			active[id] = false
		}
	}
	return active, nil
}

func enabledPlugins(ctx context.Context) (map[string]bool, error) {
	ids, err := db.Table(stateTable).Pluck[string](db.Writer(ctx), "plugin_id")
	if err != nil {
		return nil, err
	}
	active := make(map[string]bool, len(ids))
	for _, id := range ids {
		active[id] = true
	}
	return active, nil
}

func (m *Manager) Enable(ctx context.Context, id string) error {
	return m.enable(ctx, id, nil)
}

func (m *Manager) EnableWith(ctx context.Context, id, setup string) error {
	return m.enable(ctx, id, &setup)
}

// Install enables the initial set once. Even an empty set can be intentional after that.
func (m *Manager) Install(ctx context.Context, activating func(string)) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		first, err := db.Table(InstallationTable).InsertOrIgnore(ctx, db.Values{"step": "plugins"})
		if err != nil {
			return err
		}
		marked, err := enabledPlugins(ctx)
		if err != nil {
			return err
		}
		required := make(map[string]bool)
		for _, id := range m.ids {
			if !m.catalog.IsPermanent(id) {
				continue
			}
			required[id] = true
			for _, dep := range m.requires[id] {
				required[dep] = true
			}
		}
		for _, id := range m.catalog.IDs() {
			if marked[id] || (first == 0 && !required[id]) {
				continue
			}
			activating(id)
			if err := m.EnableWith(ctx, id, ""); err != nil {
				return fmt.Errorf("%s: %w", lang.Get(ctx, "core.install.enable", "plugin", id), err)
			}
		}
		return nil
	})
}

func (m *Manager) enable(ctx context.Context, id string, setup *string) error {
	active, err := m.stateForChange(ctx, id)
	if err != nil {
		return err
	}
	return m.enableFrom(ctx, id, setup, active)
}

func (m *Manager) enableFrom(ctx context.Context, id string, setup *string, active map[string]bool) error {
	if conflict := m.enableConflict(id, active, setup); conflict != nil {
		return fmt.Errorf("catchadmin: cannot enable %q; %w", id, conflict)
	}
	if active[id] {
		return nil
	}
	beforeEnable := m.catalog.BeforeEnable(id)
	if beforeEnable == nil && setup != nil && *setup != "" {
		return fmt.Errorf("plugin %q does not accept a setup argument", id)
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		if beforeEnable != nil {
			if err := beforeEnable(ctx, *setup); err != nil {
				return err
			}
		}
		if err := event.Dispatch(ctx, plugin.Enabling{ID: id}); err != nil {
			return err
		}
		return db.Table(stateTable).Insert(ctx, db.Values{"plugin_id": id})
	})
}

func (m *Manager) Disable(ctx context.Context, id string) error {
	active, err := m.stateForChange(ctx, id)
	if err != nil {
		return err
	}
	if !active[id] {
		return nil
	}
	if conflict := m.disableConflict(id, active); conflict != nil {
		return fmt.Errorf("catchadmin: cannot disable %q; %w", id, conflict)
	}
	_, err = db.Table(stateTable).WhereEq("plugin_id", id).Delete(ctx)
	return err
}

func (m *Manager) stateForChange(ctx context.Context, id string) (map[string]bool, error) {
	if !m.catalog.Has(id) {
		return nil, fmt.Errorf("catchadmin: %w %q", plugin.ErrUnknown, id)
	}
	return enabledPlugins(ctx)
}

// Map presence is the persisted marker even when a new dependency prevents activation.
func (m *Manager) enableConflict(id string, state map[string]bool, setup *string) *plugin.ConflictError {
	var missing []string
	for _, dep := range m.requires[id] {
		if _, marked := state[dep]; !marked {
			missing = append(missing, dep)
		}
	}
	if len(missing) > 0 {
		return &plugin.ConflictError{Code: plugin.MissingDependencies, Plugins: missing}
	}
	if !state[id] && setup == nil && m.catalog.BeforeEnable(id) != nil {
		return &plugin.ConflictError{Code: plugin.SetupRequired}
	}
	return nil
}

func (m *Manager) disableConflict(id string, state map[string]bool) *plugin.ConflictError {
	if m.catalog.IsPermanent(id) {
		return &plugin.ConflictError{Code: plugin.Permanent}
	}
	var dependents []string
	for _, other := range m.dependents[id] {
		if _, marked := state[other]; marked {
			dependents = append(dependents, other)
		}
	}
	if len(dependents) > 0 {
		return &plugin.ConflictError{Code: plugin.ActiveDependents, Plugins: dependents}
	}
	return nil
}
