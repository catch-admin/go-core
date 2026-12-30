// Package installer initializes a CatchAdmin application from the project root.
package installer

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"go.catchadmin.com/catchadmin/internal/builtin"
	"go.catchadmin.com/catchadmin/internal/lifecycle"
	"go.catchadmin.com/catchadmin/plugin"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/lang"
)

type Command struct {
	state                     *lifecycle.Manager
	env                       *config.Env
	skipFrontend, prod, noDev bool
	externalDB                bool
	locale                    string
	devEnv                    []string
}

func New(state *lifecycle.Manager, env *config.Env) *Command {
	// App.Run exports .env after registration. Capture process overrides now.
	return &Command{
		state: state, env: env, externalDB: os.Getenv("DATABASE_URL") != "",
		locale: os.Getenv("APP_LOCALE"), devEnv: os.Environ(),
	}
}

func (*Command) Name() string        { return builtin.InstallCommand }
func (*Command) Description() string { return "Install CatchAdmin and initialize registered plugins" }

func (cmd *Command) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&cmd.skipFrontend, "skip-frontend", false, "仅初始化后端")
	flags.BoolVar(&cmd.noDev, "no-dev", false, "安装完成后不启动开发服务")
	flags.BoolVar(&cmd.prod, "prod", false, "为新项目生成生产环境配置")
}

func (cmd *Command) Run(ctx context.Context, c *console.Console) error {
	locale := installLocale(cmd.locale)
	ctx = lang.WithLocale(ctx, locale)
	// Only the web installer child receives the two Admin answers on stdin.
	// Never put the administrator password in argv, the environment or a file.
	if os.Getenv(webWorker) == "1" && cmd.skipFrontend && cmd.noDev && c.Input == nil {
		return cmd.installPlugins(ctx, console.New(io.LimitReader(os.Stdin, 2048), io.Discard, c.Stderr()))
	}
	root := config.Root()
	if !cmd.skipFrontend {
		if err := checkFrontend(ctx, root); err != nil {
			return err
		}
	}
	showBrand(ctx, c)
	if err := ctx.Err(); err != nil {
		return err
	}
	changes, err := cmd.configure(ctx, c, root)
	if err != nil {
		return err
	}
	if len(changes) > 0 {
		// Laravel builds services and exports .env before command execution.
		// Restart with the changed values, including previously blank variables.
		args := []string{cmd.Name()}
		if cmd.skipFrontend {
			args = append(args, "--skip-frontend")
		}
		if cmd.prod {
			args = append(args, "--prod")
		}
		// These values are only for the restarted process, never for .env.
		changes["APP_LOCALE"] = locale
		changes[installRestart] = "1"
		if err := application(ctx, c, c.Stderr(), changes, args...); err != nil {
			return err
		}
	} else if err := cmd.initialize(ctx, c, root); err != nil {
		return err
	}

	// Only the original invocation owns the terminal and starts dev. The
	// restarted process inherits temporary settings used for installation.
	if os.Getenv(installRestart) == "1" {
		return nil
	}
	c.Success(lang.Get(ctx, "core.install.complete"))
	env := config.From(ctx).App.Env
	if value := changes["APP_ENV"]; value != "" {
		env = config.Environment(value)
	}
	cmd.startDev(ctx, c, root, env)
	return nil
}

func (cmd *Command) initialize(ctx context.Context, c *console.Console, root string) error {
	var port string
	var err error
	if !cmd.skipFrontend {
		app := config.From(ctx).App
		port, err = frontendEnv(ctx, filepath.Join(root, "frontend"), app.Name, app.URL, cmd.env.String("CATCHADMIN_ROUTE_PREFIX", "/admin"), app.Env == config.Production)
		if err != nil {
			return err
		}
	}

	progress := &migrationOutput{ctx: ctx, console: c}
	err = application(ctx, c, progress, nil, "migrate")
	progress.finish(err)
	if err != nil {
		return err
	}
	c.Step(lang.Get(ctx, "core.install.initialize"))
	if err := cmd.installPlugins(ctx, c); err != nil {
		return err
	}
	if db.From(ctx).Dialect() == db.SQLite {
		if err := markInstalled(root); err != nil {
			return err
		}
	}
	if !cmd.skipFrontend {
		return installFrontend(ctx, c, root, port, nil)
	}
	return nil
}

func application(ctx context.Context, c *console.Console, stderr io.Writer, changes map[string]string, args ...string) error {
	path, err := os.Executable()
	if err != nil {
		return err
	}
	if c.Input == nil {
		args = append(args, "--no-interaction")
	}
	child := exec.CommandContext(ctx, path, args...)
	child.Stdin, child.Stdout, child.Stderr = c.Input, c.Stdout(), stderr
	child.Env = os.Environ()
	for key, value := range changes {
		child.Env = append(child.Env, key+"="+value)
	}
	err = child.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() > 0 {
		return console.Exit(exit.ExitCode())
	}
	return err
}

func (cmd *Command) installPlugins(ctx context.Context, c *console.Console) error {
	if err := cmd.state.Install(ctx, func(id string) {
		c.Step(lang.Get(ctx, "core.install.enable", "plugin", id))
	}); err != nil {
		return err
	}
	if err := event.Dispatch(ctx, plugin.Installing{Console: c}); err != nil {
		return err
	}
	_, err := db.Table(lifecycle.InstallationTable).InsertOrIgnore(ctx, db.Values{"step": "completed"})
	return err
}
