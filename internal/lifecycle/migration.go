package lifecycle

import (
	"context"

	"go.catchadmin.com/catchadmin/internal/builtin"
	"go.laravel.com/db"
	"go.laravel.com/schema"
)

const stateTable = "catchadmin_plugins"
const InstallationTable = "catchadmin_installation"

var Migrations = []db.Migration{
	{
		// The migration record must precede the host's first create_users_table.
		Name: builtin.InstallationMigration,
		Run: func(ctx context.Context) error {
			if exists, err := schema.HasColumn(ctx, InstallationTable, "step"); err != nil || exists {
				return err
			}
			return schema.Create(ctx, InstallationTable, func(t *schema.Blueprint) {
				t.String("step").Primary()
			})
		},
	},
	{
		Name: builtin.PluginStateMigration,
		Run: func(ctx context.Context) error {
			return schema.Create(ctx, stateTable, func(t *schema.Blueprint) {
				t.String("plugin_id").Primary()
			})
		},
	},
}
