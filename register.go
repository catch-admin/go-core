package catchadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/lang"
	"go.laravel.com/routing"
	"go.laravel.com/schedule"
	"go.laravel.com/web"

	"go.catchadmin.com/catchadmin/api"
	"go.catchadmin.com/catchadmin/internal/lifecycle"
	"go.catchadmin.com/catchadmin/plugin"
)

func registerPlugins(reg *laravel.Registrar, catalog *plugin.Catalog, state *lifecycle.Manager, prefix string) {
	reg.Errors(web.Errors{Render: func(r *web.Request, err error) *web.Response {
		if !catalog.HasRoute(r.Route().Name) {
			return nil
		}
		return api.RenderError(r, err)
	}})

	// Laravel applies the host's API middleware settings after package registration.
	var middleware *laravel.Middleware
	reg.Middleware(func(m *laravel.Middleware) { middleware = m })

	for _, entry := range catalog.Entries() {
		id, definition := entry.Manifest.ID, entry.Plugin
		reg.Migrations(definition.Migrations...)
		reg.Seeders(definition.Seeders...)
		reg.Commands(definition.BindCommands(id, state.Enabled)...)
		for _, listener := range definition.Listeners {
			reg.Listeners(listener.Bind(id, state.Enabled))
		}
		if len(definition.Ticks) > 0 || len(definition.ScheduledCalls) > 0 {
			registerTasks(reg, id, definition, state.Enabled)
		}
		if definition.Routes != nil {
			reg.Bare(func(router *routing.Router, _ *config.Config) {
				admin := router.Prefix(prefix).JSON().Middleware(web.MiddlewareFunc(prepareRequest)).Middleware(middleware.API...)
				definition.Routes(admin.Middleware(requireEnabled(id, state)))
			})
		}
	}

	reg.Schedule(loadScheduledTasks)
}

func prepareRequest(r *web.Request, next web.Next) *web.Response {
	// Laravel registers packages before it builds the app. Its HTTP server
	// exposes the app as the handler once requests start arriving.
	runtime := From(r)
	if server, ok := r.Value(http.ServerContextKey).(*http.Server); ok && runtime.Application() == nil {
		if app, ok := server.Handler.(*laravel.App); ok && From(app.Context(r)) == runtime {
			runtime.app.CompareAndSwap(nil, app)
		}
	}
	return next(r.WithContext(lang.WithLocale(r.Context(), r.PreferredLocale())))
}

func loadScheduledTasks(ctx context.Context, s *schedule.Schedule) {
	// Laravel also builds the schedule for HTTP and migrations, before tables may exist.
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		switch arg {
		case "schedule:run", "schedule:work", "schedule:list":
			if err := From(ctx).RegisterScheduledTasks(ctx, s); err != nil {
				laravel.Report(ctx, err)
			}
		}
		return
	}
}

func registerTasks(reg *laravel.Registrar, id string, d plugin.Definition, enabled plugin.Enabled) {
	active := func(ctx context.Context) (bool, error) {
		return enabled(ctx, id)
	}
	for _, tick := range d.Ticks {
		run := tick.Run
		tick.Name = id + "." + tick.Name
		tick.Run = func(ctx context.Context) error {
			ok, err := active(ctx)
			if err != nil || !ok {
				return err
			}
			return run(ctx)
		}
		reg.Ticks(tick)
	}
	if len(d.ScheduledCalls) == 0 {
		return
	}
	reg.Schedule(func(_ context.Context, s *schedule.Schedule) {
		for _, call := range d.ScheduledCalls {
			name := id + "." + call.Name
			task := s.Call(name, call.Run).When(active)
			call.Configure(task)
			// Keep the plugin's identity and lock key even if Configure sets a name.
			task.Name(name)
		}
	})
}

var ErrScheduledTaskBusy = errors.New("scheduled task already running")

// RegisterScheduledTasks loads a snapshot of saved tasks into a custom schedule.
func (r *Runtime) RegisterScheduledTasks(ctx context.Context, s *schedule.Schedule) error {
	var failures []error
	names := make(map[string]bool)
	for _, task := range s.Tasks() {
		names[task.Name] = true
	}
	for _, entry := range r.catalog.Entries() {
		source, load := entry.Manifest.ID, entry.Plugin.LoadScheduledTasks
		if load == nil {
			continue
		}
		enabled, err := r.state.Enabled(ctx, source)
		if err != nil {
			return err
		}
		if !enabled {
			continue
		}
		tasks, err := load(ctx)
		if err != nil {
			failures = append(failures, fmt.Errorf("load schedules for %q: %w", source, err))
			continue
		}
		for _, task := range tasks {
			name := scheduledName(source, task.ID)
			if names[name] {
				failures = append(failures, fmt.Errorf("duplicate scheduled task %q", name))
				continue
			}
			if err := r.registerScheduledTask(s, source, task); err != nil {
				failures = append(failures, fmt.Errorf("%s: %w", name, err))
				continue
			}
			names[name] = true
		}
	}
	return errors.Join(failures...)
}

// ScheduledTaskInfo identifies the saved task that a scheduler attempt uses.
type ScheduledTaskInfo struct {
	ID            int64
	Name, Handler string
}

var attemptInfo = laravel.OnceFor(func(context.Context, string) (*ScheduledTaskInfo, error) {
	return new(ScheduledTaskInfo), nil
})

// ScheduledTaskSnapshot returns the registered identity for a scheduler lifecycle event.
func ScheduledTaskSnapshot(ctx context.Context, taskName string) (ScheduledTaskInfo, bool) {
	info, err := attemptInfo(ctx, taskName)
	if err != nil || info.ID == 0 {
		return ScheduledTaskInfo{}, false
	}
	return *info, true
}

func (r *Runtime) registerScheduledTask(s *schedule.Schedule, source string, task plugin.ScheduledTask) error {
	owner, handler, err := r.resolveTask(task)
	if err != nil {
		return err
	}
	name := scheduledName(source, task.ID)
	task.Params = slices.Clone(task.Params)
	run := func(ctx context.Context) error {
		return runScheduledTask(ctx, name, handler, task)
	}

	// Laravel checks the entire schedule at startup. Isolate a malformed database row.
	check := schedule.New(schedule.Config{})
	check.Call(name, run).Cron(task.Cron)
	if err := check.Check(); err != nil {
		return err
	}
	t := s.Call(name, run).Cron(task.Cron)
	task.Options.Configure(t)
	t.When(func(ctx context.Context) (bool, error) {
		// When runs before admission locks, including attempts that fail before TaskStarting.
		info, err := attemptInfo(ctx, name)
		if err != nil {
			return false, err
		}
		*info = ScheduledTaskInfo{ID: task.ID, Name: task.Name, Handler: task.Handler}
		active, err := r.state.Active(ctx)
		return active[source] && active[owner], err
	})
	return nil
}

// RunScheduledTask runs a saved task after the caller has authorized the request.
func (r *Runtime) RunScheduledTask(ctx context.Context, source string, task plugin.ScheduledTask) error {
	provider, ok := r.catalog.Lookup(source)
	if !ok || provider.Plugin.LoadScheduledTasks == nil {
		return fmt.Errorf("unknown schedule provider %q", source)
	}
	owner, handler, err := r.resolveTask(task)
	if err != nil {
		return err
	}
	for _, id := range slices.Compact([]string{source, owner}) {
		active, err := r.state.Enabled(ctx, id)
		if err != nil {
			return err
		}
		if !active {
			return fmt.Errorf("cannot run %q: plugin %q is disabled", task.Handler, id)
		}
	}
	return runScheduledTask(ctx, scheduledName(source, task.ID), handler, task)
}

func (r *Runtime) resolveTask(task plugin.ScheduledTask) (string, plugin.TaskHandler, error) {
	owner, handler, ok := r.catalog.TaskHandler(task.Handler)
	if !ok {
		return "", handler, fmt.Errorf("unknown task handler %q", task.Handler)
	}
	if task.ID <= 0 || (len(task.Params) > 0 && !json.Valid(task.Params)) {
		return "", handler, fmt.Errorf("invalid task ID or parameters for %q", task.Handler)
	}
	if err := task.Options.Validate(); err != nil {
		return "", handler, err
	}
	return owner, handler, nil
}

func scheduledName(source string, id int64) string {
	return fmt.Sprintf("%s.schedule.%d", source, id)
}

func runScheduledTask(ctx context.Context, name string, handler plugin.TaskHandler, task plugin.ScheduledTask) error {
	run := func(ctx context.Context) error {
		return handler.Run(ctx, slices.Clone(task.Params))
	}
	ttl := task.Options.OverlapDuration()
	if ttl == 0 {
		return run(ctx)
	}
	// Laravel skips concurrent scheduler runs. This lock also covers manual calls.
	ran, err := cache.Lock("catchadmin:"+name, ttl).Run(ctx, run)
	if err == nil && !ran {
		return ErrScheduledTaskBusy
	}
	return err
}

func requireEnabled(id string, state *lifecycle.Manager) web.MiddlewareFunc {
	return func(r *web.Request, next web.Next) *web.Response {
		ctx, active, err := state.ForRequest(r.Context(), id)
		if err != nil {
			return web.Fail(err)
		}
		if !active {
			return web.Abort(http.StatusNotFound)
		}
		return next(r.WithContext(ctx))
	}
}
