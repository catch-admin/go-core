// Package devtools provides local development commands for the host's compiled plugins.
package devtools

import (
	"context"
	"embed"
	"flag"
	"os"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"

	"go.catchadmin.com/catchadmin/internal/builtin"
	"go.catchadmin.com/catchadmin/internal/devtools/contract"
	"go.catchadmin.com/catchadmin/internal/devtools/generator"
	"go.catchadmin.com/catchadmin/internal/devtools/inspect"
	"go.catchadmin.com/catchadmin/internal/devtools/plugininstall"
	"go.catchadmin.com/catchadmin/internal/devtools/report"
	"go.catchadmin.com/catchadmin/internal/devtools/verify"
	"go.catchadmin.com/catchadmin/internal/lifecycle"
)

const (
	agentInit      = "catch:agent:init"
	inspectCommand = "catch:inspect"
	makePlugin     = "catch:make:plugin"
	makeCRUD       = "catch:make:crud"
	check          = "catch:check"
	generateAPI    = "catch:gen:api"
	generateTypes  = "catch:gen:types"
	snapshot       = contract.SnapshotCommand
	checkUpgrade   = contract.CheckUpgradeCommand
)

func Commands(state *lifecycle.Manager, prefix string, agentFiles embed.FS) []laravel.Command {
	cmd := func(name, description string) *command {
		return &command{name: name, description: description, selection: contract.Selection{Catalog: state.Catalog(), Prefix: prefix}}
	}
	agent := cmd(agentInit, "Install or update CatchAdmin skills")
	agent.agentFiles = agentFiles
	checks := cmd(check, "Check plugin access rules, menus and components")
	// App.Run exports the host .env after registration. Keep the caller's
	// environment so child tests and builds can load their own configuration.
	checks.env = os.Environ()
	install := cmd(builtin.InstallPluginCommand, "Install a trusted GitHub plugin, migrate its dependencies and enable it")
	install.installer = &plugininstall.Installer{State: state, Env: checks.env}
	return []laravel.Command{
		agent,
		install,
		cmd(inspectCommand, "Inspect plugins, routes, models, tables, Vue components and public Core APIs"),
		cmd(makePlugin, "Create a CatchAdmin plugin and optionally register it with the host"),
		cmd(makeCRUD, "Create a CRUD resource and its Vue page inside a plugin"),
		checks,
		cmd(generateAPI, "Generate OpenAPI documentation from named plugin routes"),
		cmd(generateTypes, "Generate TypeScript from declared plugin operations"),
		cmd(snapshot, "Capture plugin contracts for a future upgrade check"),
		cmd(checkUpgrade, "Compare current plugin contracts against --from"),
	}
}

type command struct {
	name, description            string
	selection                    contract.Selection
	agentFiles                   embed.FS
	installer                    *plugininstall.Installer
	env                          []string
	title, spec, output, from    string
	model, table, component, api string
	related, verify              bool
	register, dryRun, json       bool
}

func (cmd *command) Name() string        { return cmd.name }
func (cmd *command) Description() string { return cmd.description }

func (cmd *command) Arguments() []laravel.Argument {
	id := laravel.Argument{Name: "id", Description: "Plugin ID, e.g. article", Required: true}
	switch cmd.name {
	case builtin.InstallPluginCommand:
		return []laravel.Argument{{Name: "source", Description: "Public GitHub owner/repository[@v1.2.3]", Required: true}}
	case makePlugin:
		id.Description = "Plugin ID, e.g. article. For public plugins, consider an author or brand prefix, e.g. jackarticle."
		return []laravel.Argument{id}
	case makeCRUD:
		return []laravel.Argument{id, {Name: "resource", Description: "Singular Go name, e.g. Post", Required: true}}
	}
	return nil
}

func (cmd *command) Flags(f *flag.FlagSet) {
	f.BoolVar(&cmd.json, "json", false, "Write a single JSON report to stdout")
	switch cmd.name {
	case makePlugin:
		f.StringVar(&cmd.title, "title", "", "Display title (defaults to ID)")
		f.BoolVar(&cmd.register, "register", false, "Add this entry to the application's plugin list")
	case makeCRUD:
		f.StringVar(&cmd.spec, "spec", "", "Resource JSON file (defaults to title and status fields)")
	case inspectCommand, check, generateAPI, generateTypes, snapshot, checkUpgrade:
		f.StringVar(&cmd.selection.Plugin, "plugin", "", "Only include this plugin ID")
	}
	switch cmd.name {
	case inspectCommand:
		f.StringVar(&cmd.selection.Route, "route", "", "Select a named route")
		f.BoolVar(&cmd.related, "related", false, "Find related source code and callers for --route")
		f.StringVar(&cmd.model, "model", "", "Find a Go model by type name")
		f.StringVar(&cmd.table, "table", "", "Inspect a database table, models and migrations")
		f.StringVar(&cmd.component, "component", "", "Find a Vue component and its usages")
		f.StringVar(&cmd.api, "api", "", "Inspect a public Core package or symbol, e.g. resource.Paginate")
	case check:
		f.BoolVar(&cmd.verify, "verify", false, "Also check schema and types, run Go checks, tests and frontend scripts")
		f.BoolVar(&cmd.dryRun, "dry-run", false, "Preview --verify without running tests, builds or database checks")
	case checkUpgrade:
		f.StringVar(&cmd.from, "from", "", "Path to a previous catch:snapshot JSON file (required)")
	case snapshot, generateAPI:
		f.StringVar(&cmd.output, "output", "", "Output file relative to the host root")
	}
	switch cmd.name {
	case agentInit, makePlugin, makeCRUD, generateAPI, generateTypes, snapshot, builtin.InstallPluginCommand:
		f.BoolVar(&cmd.dryRun, "dry-run", false, "Preview changes without writing files")
	}
}

func (cmd *command) Run(ctx context.Context, c *console.Console) error {
	r := &report.Report{Command: cmd.name, DryRun: cmd.dryRun}
	selection := cmd.selection
	switch cmd.name {
	case builtin.InstallPluginCommand:
		if !cmd.json {
			c.Step("检查 GitHub 插件源码和 Go 依赖")
		}
		cmd.installer.Install(ctx, c.Args[0], r)
		return plugininstall.Print(c, cmd.json, r)
	case agentInit:
		cmd.initAgent(ctx, r)
	case inspectCommand:
		query := inspect.Query{
			Selection: selection, Related: cmd.related,
			Model: cmd.model, Table: cmd.table, Component: cmd.component, API: cmd.api,
		}
		query.Run(ctx, r)
	case makePlugin:
		generator.Plugin(ctx, selection.Catalog, c.Args[0], cmd.title, cmd.register, r)
	case makeCRUD:
		generator.CRUD(ctx, selection.Catalog, c.Args[0], c.Args[1], cmd.spec, r)
	case check:
		checks := verify.Check{Selection: selection, Full: cmd.verify, Env: cmd.env}
		checks.Run(ctx, r)
	case generateAPI:
		selection.GenerateAPI(ctx, cmd.output, r)
	case generateTypes:
		selection.GenerateTypes(r)
	case snapshot:
		selection.Snapshot(ctx, cmd.output, r)
	case checkUpgrade:
		selection.CheckUpgrade(ctx, cmd.from, r)
	}
	if len(r.Files) > 0 {
		r.Apply(config.From(ctx).App.BasePath)
	}
	if cmd.name == makePlugin && !r.Failed() {
		generator.PluginIDHint(r, c.Args[0])
	}
	return r.Print(c, cmd.json)
}
