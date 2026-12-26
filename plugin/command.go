package plugin

import (
	"context"
	"flag"
	"fmt"
	"os"
	"reflect"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"
)

// BindCommands applies the plugin's runtime state check to its console commands.
func (d Definition) BindCommands(owner string, enabled Enabled) []laravel.Command {
	commands := make([]laravel.Command, len(d.Commands))
	for i, cmd := range d.Commands {
		commands[i] = &guardedCommand{Command: cmd, owner: owner, enabled: enabled}
	}
	return commands
}

func (names registryNames) checkCommands(owner string, commands []laravel.Command) error {
	for _, cmd := range commands {
		if cmd == nil {
			return fmt.Errorf("nil command")
		}
		name := cmd.Name()
		if err := claim(names.commands, "command", name, owner); err != nil {
			return err
		}
		command := guardedCommand{Command: cmd}
		if err := validateArguments(command.Arguments()); err != nil {
			return fmt.Errorf("command %q: %w", name, err)
		}
		for _, alias := range command.Aliases() {
			if err := claim(names.commands, "command alias", alias, owner); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateArguments(arguments []laravel.Argument) error {
	seen := make(map[string]bool, len(arguments))
	optional := false
	for i, arg := range arguments {
		switch {
		case strings.TrimSpace(arg.Name) == "":
			return fmt.Errorf("argument %d has an empty name", i+1)
		case seen[arg.Name]:
			return fmt.Errorf("duplicate argument name %q", arg.Name)
		case optional && arg.Required:
			return fmt.Errorf("required argument %q follows an optional argument", arg.Name)
		case arg.Many && i != len(arguments)-1:
			return fmt.Errorf("variadic argument %q must be last", arg.Name)
		}
		seen[arg.Name] = true
		optional = !arg.Required
	}
	return nil
}

type guardedCommand struct {
	laravel.Command
	owner   string
	enabled Enabled
}

func (c *guardedCommand) Run(ctx context.Context, cli *console.Console) error {
	ok, err := c.enabled(ctx, c.owner)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("plugin %q is disabled", c.owner)
	}
	return c.Command.Run(ctx, cli)
}

func (c *guardedCommand) Flags(flags *flag.FlagSet) {
	// Laravel calls Flags on a fresh outer command. Give that invocation its own receiver too.
	c.Command = cloneCommand(c.Command)
	if cmd, ok := c.Command.(interface{ Flags(*flag.FlagSet) }); ok {
		cmd.Flags(flags)
	}
}

func cloneCommand(cmd laravel.Command) laravel.Command {
	v := reflect.ValueOf(cmd)
	if !v.IsValid() || (v.Kind() == reflect.Pointer && v.IsNil()) {
		return nil
	}
	if v.Kind() != reflect.Pointer || v.Elem().Kind() != reflect.Struct {
		return cmd
	}
	cloned := reflect.New(v.Elem().Type())
	cloned.Elem().Set(v.Elem())
	return cloned.Interface().(laravel.Command)
}

func (c *guardedCommand) Arguments() []laravel.Argument {
	if cmd, ok := c.Command.(interface{ Arguments() []laravel.Argument }); ok {
		return cmd.Arguments()
	}
	return nil
}

func (c *guardedCommand) Aliases() []string {
	if cmd, ok := c.Command.(interface{ Aliases() []string }); ok {
		return cmd.Aliases()
	}
	return nil
}

func (c *guardedCommand) Signals() []os.Signal {
	if cmd, ok := c.Command.(interface{ Signals() []os.Signal }); ok {
		return cmd.Signals()
	}
	return nil
}

func (c *guardedCommand) LongRunning() bool {
	cmd, ok := c.Command.(interface{ LongRunning() bool })
	return ok && cmd.LongRunning()
}

func (c *guardedCommand) WithTicks() bool {
	cmd, ok := c.Command.(interface{ WithTicks() bool })
	return ok && cmd.WithTicks()
}
