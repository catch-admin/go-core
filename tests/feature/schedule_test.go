package feature_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/schedule"

	"go.catchadmin.com/catchadmin"
	"go.catchadmin.com/catchadmin/plugin"
	"go.catchadmin.com/catchadmin/tests/testapp"
)

func TestProviderLoadsSavedTasksOnlyForSchedulerCommands(t *testing.T) {
	loads := 0
	planner := plugin.Entry{Manifest: plugin.Manifest{ID: "planner", Version: "1.0.0"}}
	planner.Plugin.ScheduleHandlers = map[string]plugin.TaskHandler{
		"daily": {Title: "Daily report", Run: func(context.Context, json.RawMessage) error { return nil }},
	}
	planner.Plugin.LoadScheduledTasks = func(context.Context) ([]plugin.ScheduledTask, error) {
		loads++
		return []plugin.ScheduledTask{{ID: 7, Handler: "planner.daily", Cron: "0 8 * * *"}}, nil
	}
	packages := []laravel.Package{catchadmin.ServiceProvider(planner)}
	ctx := testapp.New(t, laravel.Options{Packages: packages}).Context()
	if err := catchadmin.From(ctx).Enable(ctx, "planner"); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		args string
		want int
	}{
		{"serve", 0},
		{"migrate", 0},
		{"help schedule:list", 0},
		{"schedule:list --json", 1},
		{"-v schedule:run", 1},
		{"schedule:work", 1},
	} {
		t.Run(tc.args, func(t *testing.T) {
			original := os.Args
			t.Cleanup(func() { os.Args = original })
			os.Args = append([]string{"app"}, strings.Fields(tc.args)...)
			loads = 0
			client := laraveltest.New(t, laravel.Options{
				Packages: packages,
				Config:   config.From(ctx),
				DB:       db.From(ctx),
				Schedule: func(_ context.Context, s *schedule.Schedule) {
					tasks := s.Tasks()
					if len(tasks) != tc.want || (tc.want == 1 && tasks[0].Name != "planner.schedule.7") {
						t.Fatalf("tasks before host registration: %v", tasks)
					}
				},
			})
			client.AssertNothingReported()
			if loads != tc.want {
				t.Fatalf("loaded saved tasks %d times, want %d", loads, tc.want)
			}
		})
	}
}

func TestScheduledTaskLoadingAndManualRun(t *testing.T) {
	task := plugin.ScheduledTask{ID: 7, Handler: "orders.close", Cron: "*/5 * * * *", Params: json.RawMessage(`{"days":7}`)}
	calls, loads := 0, 0
	orders := plugin.Entry{Manifest: plugin.Manifest{ID: "orders", Version: "1.0.0"}}
	orders.Plugin.ScheduleHandlers = map[string]plugin.TaskHandler{
		"close": {Title: "Close orders", Run: func(ctx context.Context, params json.RawMessage) error {
			calls++
			if calls != 1 || string(params) != string(task.Params) {
				t.Fatal("unexpected handler invocation")
			}
			if err := catchadmin.From(ctx).RunScheduledTask(ctx, "planner", task); !errors.Is(err, catchadmin.ErrScheduledTaskBusy) {
				t.Fatalf("overlapping run: %v", err)
			}
			return nil
		}},
	}
	planner := plugin.Entry{Manifest: plugin.Manifest{ID: "planner", Version: "1.0.0"}}
	planner.Plugin.LoadScheduledTasks = func(context.Context) ([]plugin.ScheduledTask, error) {
		loads++
		bad := task
		bad.ID, bad.Cron = 8, "invalid"
		return []plugin.ScheduledTask{bad, task, task}, nil
	}
	client, _ := newAnnouncementHost(t, laravel.Routes{}, orders, planner)
	ctx := client.Context()
	app := catchadmin.From(ctx)
	s := schedule.New(schedule.Config{})
	if err := app.RegisterScheduledTasks(ctx, s); err != nil || loads != 0 {
		t.Fatalf("inactive provider: loads=%d err=%v", loads, err)
	}
	for _, id := range []string{"planner", "orders"} {
		if err := app.Enable(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	err := app.RegisterScheduledTasks(ctx, s)
	if err == nil || !strings.Contains(err.Error(), "planner.schedule.8") || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("invalid rows: %v", err)
	}
	tasks := s.Tasks()
	if loads != 1 || len(tasks) != 1 || tasks[0].Name != "planner.schedule.7" || tasks[0].Expression != task.Cron || !tasks[0].OnOneRunner || calls != 0 {
		t.Fatalf("tasks=%v loads=%d calls=%d", tasks, loads, calls)
	}
	if err := app.RunScheduledTask(ctx, "planner", task); err != nil || calls != 1 {
		t.Fatalf("run: calls=%d err=%v", calls, err)
	}
	for _, invalid := range []plugin.ScheduledTask{
		{ID: 7, Handler: "orders.missing"},
		{ID: 7, Handler: task.Handler, Params: json.RawMessage("{")},
		{ID: 0, Handler: task.Handler},
	} {
		if err := app.RunScheduledTask(ctx, "planner", invalid); err == nil {
			t.Errorf("accepted invalid task %+v", invalid)
		}
	}
	if err := app.Disable(ctx, "orders"); err != nil {
		t.Fatal(err)
	}
	if err := app.RunScheduledTask(ctx, "planner", task); err == nil || calls != 1 {
		t.Fatal("disabled handler ran")
	}
}
