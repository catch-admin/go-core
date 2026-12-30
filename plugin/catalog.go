package plugin

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
	"go.catchadmin.com/catchadmin/internal/builtin"
	"go.catchadmin.com/catchadmin/internal/dependencies"
	"go.laravel.com/web"
)

// Catalog is the validated, application-local list of compiled plugins.
type Catalog struct {
	order               []string
	entries             map[string]Entry
	routes              map[string]string
	routesByMiddleware  map[string][]string
	middlewareContracts map[string]MiddlewareContract
	permissions         map[string]string
	dependencies        map[string][]string
	taskStoreOwner      string
}

// NewCatalog validates plugin declarations and orders them by dependency.
func NewCatalog(entries ...Entry) (*Catalog, error) {
	c := &Catalog{
		entries:             make(map[string]Entry, len(entries)),
		dependencies:        make(map[string][]string, len(entries)),
		routes:              make(map[string]string),
		routesByMiddleware:  make(map[string][]string),
		middlewareContracts: make(map[string]MiddlewareContract),
		permissions:         make(map[string]string),
	}
	versions := make(map[string]*semver.Version, len(entries))
	for _, entry := range entries {
		m := &entry.Manifest
		requires, err := dependencies.Merge(m.ID, m.Requires, m.Dependencies.Plugins)
		if err != nil {
			return nil, err
		}
		m.Requires = requires
		if err := dependencies.ValidateBackend(m.ID, m.Dependencies.Backend); err != nil {
			return nil, err
		}
		version, err := m.validate()
		if err != nil {
			return nil, err
		}
		if err := c.add(entry); err != nil {
			return nil, err
		}
		versions[entry.Manifest.ID] = version
	}

	names := newRegistryNames()
	ids := slices.Sorted(maps.Keys(c.entries))
	for _, id := range ids {
		entry := c.entries[id]
		deps, err := entry.Manifest.dependencies(versions)
		if err != nil {
			return nil, err
		}
		if err := c.registerContributions(entry, names); err != nil {
			return nil, fmt.Errorf("plugin %s: %w", id, err)
		}
		c.dependencies[id] = deps
	}

	// A target page may be declared by a plugin that sorts after its consumer.
	for _, id := range ids {
		m := c.entries[id].Manifest
		for key, name := range m.PermissionMenus {
			if c.permissions[key] != id {
				return nil, fmt.Errorf("plugin %s must declare permission %q to assign its menu", id, key)
			}
			owner, ok := names.pages[name]
			if !ok {
				return nil, fmt.Errorf("plugin %s permission %q requires a page named %q", id, key, name)
			}
			if _, required := m.Requires[owner]; owner != id && !required {
				return nil, fmt.Errorf("plugin %s permission %q on page %q requires an explicit dependency on %s", id, key, name, owner)
			}
		}
	}

	order, err := sortedPlugins(ids, c.dependencies)
	if err != nil {
		return nil, err
	}
	c.order = order
	return c, nil
}

func (c *Catalog) add(entry Entry) error {
	m := entry.Manifest
	if c.Has(m.ID) {
		return fmt.Errorf("duplicate plugin ID %q", m.ID)
	}
	for _, key := range m.Permissions {
		if err := claim(c.permissions, "permission", key, m.ID); err != nil {
			return err
		}
	}
	c.entries[m.ID] = entry.Clone()
	return nil
}

func (c *Catalog) registerContributions(entry Entry, names registryNames) error {
	m := entry.Manifest
	if err := entry.Plugin.validate(m.ID, names); err != nil {
		return err
	}
	if err := names.checkMenus(m, m.Menus, "/", c.permissions); err != nil {
		return err
	}

	for _, setting := range m.Settings {
		if err := setting.validate(m.ID); err != nil {
			return err
		}
		if err := claim(names.settings, "setting", setting.Name, m.ID); err != nil {
			return err
		}
	}
	if err := c.registerRoutes(m, entry.Plugin.Routes); err != nil {
		return err
	}
	for _, contract := range entry.Plugin.MiddlewareContracts {
		name := web.Stack{contract.Middleware}.Names()[0]
		if previous, ok := c.middlewareContracts[name]; ok {
			if previous.Authentication != contract.Authentication || previous.Authorization != contract.Authorization {
				return fmt.Errorf("middleware %q has conflicting contracts", name)
			}
			continue
		}
		c.middlewareContracts[name] = contract
	}
	return c.registerTasks(entry)
}

// Entries returns plugins in dependency order, breaking ties by ID.
func (c *Catalog) Entries() []Entry {
	out := make([]Entry, 0, len(c.order))
	for _, id := range c.order {
		out = append(out, c.entries[id].Clone())
	}
	return out
}

// IDs returns plugin IDs in registration order.
func (c *Catalog) IDs() []string { return slices.Clone(c.order) }

func (c *Catalog) Has(id string) bool {
	_, ok := c.entries[id]
	return ok
}

// IsPermanent reports whether the plugin is protected from deactivation.
func (c *Catalog) IsPermanent(id string) bool { return c.entries[id].Plugin.Permanent }

// BeforeEnable returns the plugin's optional initialization hook.
func (c *Catalog) BeforeEnable(id string) func(context.Context, string) error {
	return c.entries[id].Plugin.BeforeEnable
}

// PermissionOwner returns the declaring plugin ID, or "" for an unknown key.
func (c *Catalog) PermissionOwner(key string) string { return c.permissions[key] }

// MiddlewareContract returns the declared access-control contract for a middleware name.
func (c *Catalog) MiddlewareContract(name string) (MiddlewareContract, bool) {
	contract, ok := c.middlewareContracts[name]
	return contract, ok
}

// PermissionKeys returns all declared permission keys in sorted order.
func (c *Catalog) PermissionKeys() []string {
	return slices.Sorted(maps.Keys(c.permissions))
}

// Manifests returns copies of selected manifests in registration order.
func (c *Catalog) Manifests(selected map[string]bool) []Manifest {
	out := make([]Manifest, 0, len(selected))
	for _, id := range c.order {
		if selected[id] {
			out = append(out, c.entries[id].Manifest.clone())
		}
	}
	return out
}

func (c *Catalog) Lookup(id string) (Entry, bool) {
	e, ok := c.entries[id]
	return e.Clone(), ok
}

// Dependencies returns the direct dependencies declared by the plugin.
func (c *Catalog) Dependencies(id string) []string {
	return slices.Clone(c.dependencies[id])
}

// HasRoute reports whether a matched Laravel route belongs to this catalog.
func (c *Catalog) HasRoute(name string) bool {
	_, ok := c.routes[name]
	return ok
}

type registryNames struct {
	menus, pages, paths, settings, commands, migrations, seeders map[string]string
}

func newRegistryNames() registryNames {
	return registryNames{
		menus:    make(map[string]string),
		pages:    make(map[string]string),
		settings: make(map[string]string),
		paths:    make(map[string]string),
		commands: map[string]string{
			builtin.InstallCommand:       "core",
			builtin.InstallPluginCommand: "core",
			builtin.ListPluginsCommand:   "core",
			builtin.EnablePluginCommand:  "core",
			builtin.DisablePluginCommand: "core",
		},
		migrations: map[string]string{
			builtin.InstallationMigration: "core",
			builtin.PluginStateMigration:  "core",
		},
		seeders: make(map[string]string),
	}
}

func claim(names map[string]string, kind, name, owner string) error {
	if name == "" || strings.TrimSpace(name) != name {
		return fmt.Errorf("plugin %s has an invalid %s name %q", owner, kind, name)
	}
	if previous, exists := names[name]; exists {
		return fmt.Errorf("%s %q belongs to both %s and %s", kind, name, previous, owner)
	}
	names[name] = owner
	return nil
}

func (names registryNames) checkMenus(m Manifest, menus []Menu, parent string, permissions map[string]string) error {
	for _, menu := range menus {
		if err := claim(names.menus, "menu", menu.Name, m.ID); err != nil {
			return err
		}
		fullPath := menu.FullPath(parent)
		if err := menu.validate(fullPath); err != nil {
			return fmt.Errorf("menu %s: %w", menu.Name, err)
		}
		if menu.Component != "" {
			names.pages[menu.Name] = m.ID
		}
		if fullPath != "" {
			if err := claim(names.paths, "menu path", fullPath, m.ID); err != nil {
				return err
			}
		}
		for _, action := range menu.Actions {
			if _, assigned := m.PermissionMenus[action.Permission]; assigned {
				return fmt.Errorf("permission %q already appears in menu %s actions", action.Permission, menu.Name)
			}
			if err := m.checkPermission(action.Permission, permissions); err != nil {
				return fmt.Errorf("menu %s action %s: %w", menu.Name, action.Title, err)
			}
		}
		if err := names.checkMenus(m, menu.Children, fullPath, permissions); err != nil {
			return err
		}
	}
	return nil
}

func (m Manifest) checkPermission(key string, owners map[string]string) error {
	owner, ok := owners[key]
	if !ok {
		return fmt.Errorf("permission %q has not been declared", key)
	}
	if _, required := m.Requires[owner]; owner != m.ID && !required {
		return fmt.Errorf("permission %q requires an explicit dependency on %s", key, owner)
	}
	return nil
}
