package lifecycle

import (
	"context"

	"go.catchadmin.com/catchadmin/internal/builtin"
	laravel "go.laravel.com"
	"go.laravel.com/console"
)

func (m *Manager) Commands() []laravel.Command {
	return []laravel.Command{
		&listCommand{manager: m},
		&changeCommand{name: builtin.EnablePluginCommand, enable: m.EnableWith},
		&changeCommand{name: builtin.DisablePluginCommand, change: m.Disable},
	}
}

type listCommand struct{ manager *Manager }

func (*listCommand) Name() string        { return builtin.ListPluginsCommand }
func (*listCommand) Description() string { return "List registered plugins and their runtime state" }
func (cmd *listCommand) Run(ctx context.Context, c *console.Console) error {
	plugins, err := cmd.manager.List(ctx)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(plugins))
	for _, plugin := range plugins {
		state := "disabled"
		if plugin.Enabled {
			state = "enabled"
		}
		entry, _ := cmd.manager.catalog.Lookup(plugin.ID)
		rows = append(rows, []string{plugin.ID, state, entry.Manifest.Title, entry.Manifest.Description})
	}
	c.Table([]string{"Plugin", "State", "Title", "Description"}, rows)
	return nil
}

type changeCommand struct {
	name   string
	change func(context.Context, string) error
	enable func(context.Context, string, string) error
}

func (cmd *changeCommand) Name() string        { return cmd.name }
func (cmd *changeCommand) Description() string { return "Set a registered plugin's runtime state" }
func (cmd *changeCommand) Arguments() []laravel.Argument {
	args := []laravel.Argument{{Name: "id", Description: "Registered plugin ID", Required: true}}
	if cmd.enable != nil {
		args = append(args, laravel.Argument{Name: "setup", Description: "Plugin-specific initialization argument"})
	}
	return args
}
func (cmd *changeCommand) Run(ctx context.Context, c *console.Console) error {
	if cmd.enable != nil {
		var setup string
		if len(c.Args) > 1 {
			setup = c.Args[1]
		}
		return cmd.enable(ctx, c.Args[0], setup)
	}
	return cmd.change(ctx, c.Args[0])
}
