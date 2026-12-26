package installer

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/lang"
)

func (cmd *Command) startDev(ctx context.Context, c *console.Console, root string, env config.Environment) {
	// Older creators start dev themselves after this command exits.
	if env != config.Local || cmd.prod || os.Getenv("CATCHADMIN_CREATOR") == "1" {
		return
	}
	if cmd.skipFrontend {
		c.Info(lang.Get(ctx, "core.install.serve"))
		return
	}
	args := []string{"laravel", "dev"}
	if _, err := exec.LookPath("laravel"); err != nil {
		args = []string{"npm", "run", "dev"}
	}
	command := strings.Join(args, " ")
	if cmd.noDev || os.Getenv("CATCHADMIN_NO_DEV") == "1" || c.Input == nil || os.Getenv("CI") != "" {
		c.Info(lang.Get(ctx, "core.install.dev", "command", command))
		return
	}

	child := exec.CommandContext(ctx, args[0], args[1:]...)
	child.Dir = root
	child.Stdin, child.Stdout, child.Stderr = c.Input, c.Stdout(), c.Stderr()
	child.Cancel = func() error { return child.Process.Signal(os.Interrupt) }
	child.WaitDelay = 10 * time.Second
	// Let dev load the newly written .env, without installer-only overrides.
	child.Env = make([]string, 0, len(cmd.devEnv))
	for _, pair := range cmd.devEnv {
		key, _, _ := strings.Cut(pair, "=")
		switch key {
		case "APP_LOCALE", "CATCHADMIN_ADMIN_PASSWORD", "PWD":
			continue
		}
		child.Env = append(child.Env, pair)
	}
	child.Env = append(child.Env, "PWD="+root)
	c.Step(lang.Get(ctx, "core.install.dev_starting", "command", command))
	if err := child.Run(); err != nil && ctx.Err() == nil {
		c.Warn(lang.Get(ctx, "core.install.dev_failed", "command", command, "error", err.Error()))
	}
}
