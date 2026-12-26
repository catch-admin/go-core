package plugin_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.catchadmin.com/catchadmin/plugin"
	laravel "go.laravel.com"
	"go.laravel.com/console"
)

func TestCatalogValidatesPositionalArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []laravel.Argument
		want string
	}{
		{"none", nil, ""},
		{"optional variadic", []laravel.Argument{{Name: "TYPE", Required: true}, {Name: "file-path", Many: true}}, ""},
		{"required variadic", []laravel.Argument{{Name: "ID", Required: true, Many: true}}, ""},
		{"empty", []laravel.Argument{{Name: ""}}, "empty name"},
		{"blank", []laravel.Argument{{Name: "  "}}, "empty name"},
		{"repeated", []laravel.Argument{{Name: "ID"}, {Name: "ID"}}, "duplicate argument"},
		{"required after optional", []laravel.Argument{{Name: "type"}, {Name: "ID", Required: true}}, "follows an optional argument"},
		{"variadic before final", []laravel.Argument{{Name: "ID", Many: true}, {Name: "tag"}}, "must be last"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := entry("files")
			e.Plugin.Commands = []laravel.Command{&reportCommand{name: "files:show", args: tc.args}}
			_, err := plugin.NewCatalog(e)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "files:show") {
				t.Fatalf("expected files:show error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestCommandReadsStateAtInvocation(t *testing.T) {
	enabled := false
	var stateErr error
	cmd := &reportCommand{name: "sample:run"}
	definition := plugin.Definition{Commands: []laravel.Command{cmd}}
	bound := definition.BindCommands("sample", func(ctx context.Context, id string) (bool, error) {
		if id != "sample" {
			t.Fatalf("owner %q", id)
		}
		return enabled, stateErr
	})[0]
	if err := bound.Run(t.Context(), nil); err == nil {
		t.Fatal("disabled command ran")
	}
	enabled = true
	if err := bound.Run(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	stateErr = errors.New("unavailable")
	if err := bound.Run(t.Context(), nil); !errors.Is(err, stateErr) {
		t.Fatal(err)
	}
	if cmd.runs != 1 {
		t.Fatalf("side effects = %d", cmd.runs)
	}
}

type reportCommand struct {
	name    string
	aliases []string
	args    []laravel.Argument
	runs    int
}

func (c *reportCommand) Name() string                  { return c.name }
func (c *reportCommand) Description() string           { return "Show a report" }
func (c *reportCommand) Arguments() []laravel.Argument { return c.args }
func (c *reportCommand) Aliases() []string             { return c.aliases }
func (c *reportCommand) Run(context.Context, *console.Console) error {
	c.runs++
	return nil
}

func TestNativeCommandRegistration(t *testing.T) {
	for _, tc := range []struct {
		cmd  laravel.Command
		want string
	}{
		{nil, "nil command"},
		{(*reportCommand)(nil), "nil command"},
		{&reportCommand{name: "reports:legacy"}, "command"},
		{&reportCommand{name: "reports:show", aliases: []string{"catch:plugin:list"}}, "command alias"},
		{&reportCommand{name: "reports:show", aliases: []string{"reports:legacy"}}, "command alias"},
		{&reportCommand{name: "reports:show", args: []laravel.Argument{{Name: ""}}}, "empty name"},
	} {
		e := entry("reports")
		e.Plugin.Commands = []laravel.Command{&reportCommand{name: "reports:legacy"}, tc.cmd}
		if _, err := plugin.NewCatalog(e); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("command %#v: got %v, want %q", tc.cmd, err, tc.want)
		}
	}

	cmd := &reportCommand{name: "reports:show", aliases: []string{"report"}}
	e := entry("reports")
	e.Plugin.Commands = []laravel.Command{cmd}
	catalog, err := plugin.NewCatalog(e)
	if err != nil {
		t.Fatal(err)
	}
	cmd.name = "changed-at-source"
	copy, _ := catalog.Lookup("reports")
	copy.Plugin.Commands[0].(*reportCommand).name = "changed-after-lookup"
	current, _ := catalog.Lookup("reports")
	if got := current.Plugin.Commands[0].Name(); got != "reports:show" {
		t.Fatalf("stored command name = %q", got)
	}
}
