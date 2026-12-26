package plugin

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"slices"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"go.catchadmin.com/catchadmin/exceltask"
)

type Entry struct {
	Manifest Manifest
	Plugin   Definition
}

// Operation describes one wire format of a named route. Query, Body and
// Response are type examples. For paginated responses pass a single row.
type Operation struct {
	Route, Summary, Description string
	Name, When                  string
	Query, Body, Response       any
	Page                        bool
	// Download is the media type of a file response. Leave Response and Page unset.
	Download string
}

// MiddlewareContract describes the access-control meaning of a middleware.
// Middleware is still attached to routes by the plugin. This metadata is only
// used by Core's route inspection and contract tools.
type MiddlewareContract struct {
	Middleware     web.Middleware
	Authentication bool
	Authorization  bool
}

type Definition struct {
	// Locales optionally provides lang/<language>.json files with plugin-relative keys.
	Locales fs.FS
	// BeforeEnable runs after prerequisites are checked, before the enabled marker is written.
	BeforeEnable func(context.Context, string) error
	// Permanent protects a plugin whose removal would change the host's authorization policy.
	Permanent bool
	// Routes registers the same named routes during catalog validation and application startup.
	Routes func(*routing.Router)
	// PermissionActions records overrides when a route uses another action's permission.
	PermissionActions   map[string]string
	MiddlewareContracts []MiddlewareContract
	Operations          []Operation
	Migrations          []db.Migration
	Seeders             []laravel.Seeder
	Commands            []laravel.Command
	Listeners           []Listener
	Ticks               []laravel.Tick
	ScheduledCalls      []ScheduledCall
	ScheduleHandlers    map[string]TaskHandler
	// LoadScheduledTasks supplies enabled schedules when the scheduler starts.
	LoadScheduledTasks func(context.Context) ([]ScheduledTask, error)
	// ExcelTasks maps named routes to queued Excel imports and exports.
	ExcelTasks     map[string]exceltask.Handler
	ExcelTaskStore exceltask.Store
}

func (d Definition) validate(owner string, names registryNames) error {
	if err := names.checkCommands(owner, d.Commands); err != nil {
		return err
	}
	for _, migration := range d.Migrations {
		if migration.Run == nil {
			return fmt.Errorf("migration %q has no Run function", migration.Name)
		}
		if err := claim(names.migrations, "migration", migration.Name, owner); err != nil {
			return err
		}
	}
	for _, seeder := range d.Seeders {
		if seeder.Run == nil {
			return fmt.Errorf("seeder %q has no Run function", seeder.Name)
		}
		if err := claim(names.seeders, "seeder", seeder.Name, owner); err != nil {
			return err
		}
	}
	for i, listener := range d.Listeners {
		if listener.bind == nil {
			return fmt.Errorf("listener %d has no callback", i)
		}
	}
	return d.validateTasks()
}

// Clone copies the declaration and its mutable metadata. Callback functions are shared.
func (entry Entry) Clone() Entry {
	entry.Manifest = entry.Manifest.clone()
	d := &entry.Plugin
	d.PermissionActions = maps.Clone(d.PermissionActions)
	d.MiddlewareContracts = slices.Clone(d.MiddlewareContracts)
	d.Operations = slices.Clone(d.Operations)
	d.Commands = slices.Clone(d.Commands)
	for i, cmd := range d.Commands {
		d.Commands[i] = cloneCommand(cmd)
	}
	d.Migrations = slices.Clone(d.Migrations)
	d.Seeders = slices.Clone(d.Seeders)
	d.Listeners = slices.Clone(d.Listeners)
	d.Ticks = slices.Clone(d.Ticks)
	d.ScheduledCalls = slices.Clone(d.ScheduledCalls)
	d.ScheduleHandlers = maps.Clone(d.ScheduleHandlers)
	d.ExcelTasks = maps.Clone(d.ExcelTasks)
	return entry
}

// Installing runs on every catch:install after activation. Listeners must be safe to retry.
type Installing struct{ Console *console.Console }

func (Installing) AtDispatch() bool { return true }

// Enabling runs after setup and before the enabled marker is written.
// The plugin being enabled and already active plugins can handle it.
type Enabling struct{ ID string }

// Listeners can veto activation before the transaction commits.
func (Enabling) AtDispatch() bool { return true }

// Enabled reads a plugin's effective state at the start of an invocation.
type Enabled func(context.Context, string) (bool, error)

// Listener binds the state check inside a typed framework listener, at callback time.
type Listener struct {
	bind func(owner string, enabled Enabled) laravel.Listener
}

func (l Listener) Bind(owner string, enabled Enabled) laravel.Listener {
	return l.bind(owner, enabled)
}

func Listen[E any](handle func(context.Context, E) error) Listener {
	return listen(handle, laravel.Listen[E])
}

func ListenAtDispatch[E any](handle func(context.Context, E) error) Listener {
	return listen(handle, laravel.ListenAtDispatch[E])
}

func listen[E any](handle func(context.Context, E) error, makeListener func(func(context.Context, E) error) laravel.Listener) Listener {
	if handle == nil {
		return Listener{}
	}
	return Listener{bind: func(owner string, enabled Enabled) laravel.Listener {
		return makeListener(func(ctx context.Context, e E) error {
			// The plugin's own activation runs before its enabled marker exists.
			if activating, ok := any(e).(Enabling); ok && activating.ID == owner {
				return handle(ctx, e)
			}
			ok, err := enabled(ctx, owner)
			if err != nil || !ok {
				return err
			}
			return handle(ctx, e)
		})
	}}
}
