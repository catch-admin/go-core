package lifecycle

import (
	"context"
	"fmt"
	"slices"

	"go.catchadmin.com/catchadmin/internal/installerr"
	"go.catchadmin.com/catchadmin/plugin"
	"go.laravel.com/db"
)

// InstallPlugin applies only the selected dependency graph. A single Migrator
// would sort all migrations by name, losing the order between plugins.
func (m *Manager) InstallPlugin(ctx context.Context, id string) ([]string, []string, error) {
	required, ok := m.requires[id]
	if !ok {
		return nil, nil, plugin.ErrUnknown
	}
	conn := db.From(ctx)
	if conn == nil {
		return nil, nil, fmt.Errorf("missing database connection")
	}
	if _, err := db.Table(stateTable).Limit(1).Pluck[string](db.Writer(ctx), "plugin_id"); err != nil {
		return nil, nil, installerr.WithCause(fmt.Errorf("cannot read plugin state, check the connection and run catch:install first"), err)
	}
	var migrations, enabled []string
	var order []string
	for _, name := range m.catalog.IDs() {
		if name != id && !slices.Contains(required, name) {
			continue
		}
		order = append(order, name)
		entry, _ := m.catalog.Lookup(name)
		if len(entry.Plugin.Migrations) == 0 {
			continue
		}
		migrator := db.Migrator{DB: conn, Migrations: entry.Plugin.Migrations}
		migrator.Starting = func(migration string) { migrations = append(migrations, migration) }
		if _, err := migrator.Migrate(ctx); err != nil {
			return migrations, nil, installerr.WithCause(fmt.Errorf("migration failed for %s. Check migration status before retrying", name), err)
		}
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		var marked map[string]bool
		for _, name := range order {
			if marked == nil {
				var err error
				marked, err = enabledPlugins(ctx)
				if err != nil {
					return installerr.WithCause(fmt.Errorf("cannot check plugin state for %s", name), err)
				}
			}
			if err := m.enableFrom(ctx, name, new(string), marked); err != nil {
				return installerr.WithCause(fmt.Errorf("cannot enable %s. Check initialization and permissions, then retry", name), err)
			}
			if !marked[name] {
				enabled = append(enabled, name)
				// Hooks and listeners can change other plugins in this transaction.
				marked = nil
			}
		}
		return nil
	})
	if err != nil {
		// Begin, commit and joined rollback errors can include driver details.
		if _, ok := err.(*installerr.Error); !ok {
			err = installerr.WithCause(fmt.Errorf("cannot complete activation for %s. Check plugin state before retrying", id), err)
		}
		return migrations, nil, err
	}
	return migrations, enabled, nil
}
