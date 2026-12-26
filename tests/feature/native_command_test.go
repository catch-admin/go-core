package feature_test

import (
	"context"
	"flag"
	"sync"
	"testing"

	"go.catchadmin.com/catchadmin/plugin"
	laravel "go.laravel.com"
	"go.laravel.com/console"
)

type showReport struct {
	format string
	runs   int
}

func (*showReport) Name() string        { return "reports:show" }
func (*showReport) Description() string { return "Show a report" }
func (*showReport) Aliases() []string   { return []string{"report"} }
func (*showReport) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "ID", Required: true}}
}
func (cmd *showReport) Flags(flags *flag.FlagSet) {
	flags.StringVar(&cmd.format, "format", "text", "Output format")
}
func (cmd *showReport) Run(_ context.Context, c *console.Console) error {
	cmd.runs++
	c.Linef("%s %s run=%d", c.Args[0], cmd.format, cmd.runs)
	return nil
}

func TestNativePluginCommand(t *testing.T) {
	client, _ := newAnnouncementHost(t, laravel.Routes{}, plugin.Entry{
		Manifest: plugin.Manifest{ID: "reports", Version: "1.0.0"},
		Plugin:   plugin.Definition{Commands: []laravel.Command{&showReport{}}},
	})
	checkDisabled := func() {
		t.Helper()
		for _, name := range []string{"reports:show", "report"} {
			client.Command(name + " sales").AssertFailed().
				AssertErrorOutputContains(`plugin "reports" is disabled`).AssertOutputMissing("run=")
		}
	}
	checkDisabled()
	client.Command("catch:plugin:enable reports").AssertSuccessful()
	client.Command("reports:show --help").AssertSuccessful().
		AssertOutputContains("<ID>").AssertOutputContains("--format").AssertOutputContains("Aliases: report")
	client.Command("report").AssertExitCode(2)
	client.Command("report --format=json sales").AssertSuccessful().AssertOutputContains("sales json run=1")
	client.Command("reports:show totals").AssertSuccessful().AssertOutputContains("totals text run=1")

	var group sync.WaitGroup
	for _, format := range []string{"csv", "html"} {
		group.Go(func() {
			client.Command("report --format=" + format + " sales").AssertSuccessful().AssertOutputContains("sales " + format + " run=1")
		})
	}
	group.Wait()
	client.Command("catch:plugin:disable reports").AssertSuccessful()
	checkDisabled()
}
