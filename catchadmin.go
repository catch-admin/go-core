// Package catchadmin integrates CatchAdmin and its plugins with Laravel.
package catchadmin

import (
	"context"
	"embed"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"

	"go.catchadmin.com/catchadmin/exceltask"
	"go.catchadmin.com/catchadmin/internal/devtools"
	"go.catchadmin.com/catchadmin/internal/devtools/contract"
	"go.catchadmin.com/catchadmin/internal/installer"
	"go.catchadmin.com/catchadmin/internal/lifecycle"
	"go.catchadmin.com/catchadmin/plugin"
)

//go:embed skills/catchadmin-*/SKILL.md
var agentFiles embed.FS

type provider struct {
	entries []plugin.Entry
}

// ServiceProvider returns the Laravel package that registers CatchAdmin with the selected plugins.
func ServiceProvider(entries ...plugin.Entry) laravel.Package {
	p := &provider{entries: make([]plugin.Entry, len(entries))}
	for i, entry := range entries {
		p.entries[i] = entry.Clone()
	}
	return p
}

func (p *provider) Register(reg *laravel.Registrar) error {
	if err := installer.CheckInstalledSQLite(reg.Config()); err != nil {
		return err
	}
	zone := reg.Env().String("APP_TIMEZONE", "Asia/Shanghai")
	if zone == "Local" {
		return fmt.Errorf("catchadmin: APP_TIMEZONE must be UTC or an IANA time zone, got %q", zone)
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return fmt.Errorf("catchadmin: invalid APP_TIMEZONE %q: %w", zone, err)
	}
	catalog, err := plugin.NewCatalog(p.entries...)
	if err != nil {
		return err
	}
	if err := registerTranslations(reg, catalog); err != nil {
		return err
	}
	state := lifecycle.New(catalog)
	prefix := reg.Env().String("CATCHADMIN_ROUTE_PREFIX", "/admin")
	contracts := contract.Selection{Catalog: catalog, Prefix: prefix}
	reg.Services(&Runtime{
		catalog: catalog, state: state, location: location,
		openAPI: sync.OnceValues(contracts.OpenAPI),
	})
	reg.Services(catalog.TaskService(state.Enabled))
	reg.Jobs(exceltask.RunTask{})
	reg.Migrations(lifecycle.Migrations...)
	reg.Commands(state.Commands()...)
	reg.Commands(installer.New(state, reg.Env()))
	if env := reg.Config().App.Env; env == config.Local || env == config.Testing {
		reg.Commands(devtools.Commands(state, prefix, agentFiles)...)
	}
	if catalog.Has("admin") && installer.RegisterWeb(reg) {
		return nil
	}
	registerPlugins(reg, catalog, state, prefix)
	return nil
}

// Runtime belongs to one host application. HTTP middleware share state for one request.
type Runtime struct {
	app      atomic.Pointer[laravel.App]
	catalog  *plugin.Catalog
	state    *lifecycle.Manager
	location *time.Location
	openAPI  func() ([]byte, error)
}

type Status = lifecycle.Status

// Location returns the business time zone configured for this host.
func Location(ctx context.Context) *time.Location { return From(ctx).location }

func From(ctx context.Context) *Runtime                         { return laravel.ServicesOf[*Runtime](ctx) }
func (r *Runtime) Catalog() *plugin.Catalog                     { return r.catalog }
func (r *Runtime) List(ctx context.Context) ([]Status, error)   { return r.state.List(ctx) }
func (r *Runtime) Enable(ctx context.Context, id string) error  { return r.state.Enable(ctx, id) }
func (r *Runtime) Disable(ctx context.Context, id string) error { return r.state.Disable(ctx, id) }

// Application returns the host app, or nil until a plugin request reaches
// the runtime through an HTTP server whose handler is the Laravel app.
func (r *Runtime) Application() *laravel.App { return r.app.Load() }

// OpenAPI returns a copy of the host's OpenAPI 3.1 JSON, built once per application.
// It includes all registered plugins, regardless of activation or caller permissions.
func (r *Runtime) OpenAPI() ([]byte, error) {
	doc, err := r.openAPI()
	return slices.Clone(doc), err
}

// ProviderActive distinguishes a disabled provider from one whose code or dependencies are missing.
func (r *Runtime) ProviderActive(ctx context.Context, id string) (bool, error) {
	if id == "" {
		return false, fmt.Errorf("catchadmin: missing provider ID")
	}
	state, err := r.state.Active(ctx)
	if err != nil {
		return false, err
	}
	active, marked := state[id]
	if marked && !active {
		return false, fmt.Errorf("catchadmin: enabled provider %q is unavailable", id)
	}
	return active, nil
}

func (r *Runtime) EnableWith(ctx context.Context, id, setup string) error {
	return r.state.EnableWith(ctx, id, setup)
}

// Active returns enabled manifests in registration order for menu and other catalog consumers.
func (r *Runtime) Active(ctx context.Context) ([]plugin.Manifest, error) {
	active, err := r.state.Active(ctx)
	if err != nil {
		return nil, err
	}
	return r.catalog.Manifests(active), nil
}

// ActiveIDs returns enabled plugin IDs without copying menu declarations.
func (r *Runtime) ActiveIDs(ctx context.Context) ([]string, error) {
	active, err := r.state.Active(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(r.catalog.IDs(), func(id string) bool { return !active[id] }), nil
}
