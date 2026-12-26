package feature_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/schema"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"go.catchadmin.com/catchadmin"
	"go.catchadmin.com/catchadmin/access"
	"go.catchadmin.com/catchadmin/api"
	"go.catchadmin.com/catchadmin/plugin"
	"go.catchadmin.com/catchadmin/resource"
	"go.catchadmin.com/catchadmin/tests/testapp"
)

type announcement struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

type announcementChanged struct{}

func TestLocationIsLocalToEachHost(t *testing.T) {
	pkg := catchadmin.ServiceProvider()
	build := func(zone string) *laraveltest.Client {
		return laraveltest.New(t, laravel.Options{Packages: []laravel.Package{pkg}}, laraveltest.Env(map[string]string{
			"APP_TIMEZONE": zone, "DATABASE_URL": "", "SESSION_DRIVER": "memory", "CACHE_STORE": "memory", "QUEUE_CONNECTION": "sync",
		}))
	}
	first, second := build(""), build("UTC")
	if got := catchadmin.Location(first.Context()).String(); got != "Asia/Shanghai" {
		t.Fatalf("default time zone = %q", got)
	}
	if got := catchadmin.Location(second.Context()).String(); got != "UTC" {
		t.Fatalf("configured time zone = %q", got)
	}
}

func TestInvalidLocationStopsRegistration(t *testing.T) {
	for _, zone := range []string{"Unknown/Zone", "Local"} {
		_, err := laravel.New(laravel.Options{
			Config:   laraveltest.Config(),
			Env:      config.NewEnv(map[string]string{"APP_TIMEZONE": zone}),
			Packages: []laravel.Package{catchadmin.ServiceProvider()},
		})
		if err == nil || !strings.Contains(err.Error(), "APP_TIMEZONE") {
			t.Fatalf("APP_TIMEZONE=%q: got %v", zone, err)
		}
	}
}

func TestCatalogIsLocalToEachHostAndRegistrationNeedsNoDatabase(t *testing.T) {
	permissions := []string{"docs.read"}
	pkg := catchadmin.ServiceProvider(plugin.Entry{Manifest: plugin.Manifest{ID: "docs", Version: "1.0.0", Permissions: permissions}})
	permissions[0] = ""
	build := func(p laravel.Package) *laraveltest.Client {
		return laraveltest.New(t, laravel.Options{Packages: []laravel.Package{p}}, laraveltest.Env(map[string]string{
			"DATABASE_URL": "", "SESSION_DRIVER": "memory", "CACHE_STORE": "memory", "QUEUE_CONNECTION": "sync",
		}))
	}
	first, second, empty := build(pkg), build(pkg), build(catchadmin.ServiceProvider())
	a, b := catchadmin.From(first.Context()), catchadmin.From(second.Context())
	if a == b || a.Catalog() == b.Catalog() {
		t.Fatal("reusing a package shared an application service")
	}
	for _, runtime := range []*catchadmin.Runtime{a, b} {
		if entry, ok := runtime.Catalog().Lookup("docs"); !ok || entry.Manifest.Permissions[0] != "docs.read" {
			t.Fatal("host lost its original plugin declaration")
		}
	}
	if got := catchadmin.From(empty.Context()).Catalog().Entries(); len(got) != 0 {
		t.Fatalf("an empty host inherited plugins: %v", got)
	}
	empty.Command("route:list").AssertSuccessful()
	empty.Command("catch:plugin:list").AssertSuccessful()
}

func TestApplicationIsLocalToEachHost(t *testing.T) {
	first, _ := newAnnouncementHost(t, laravel.Routes{})
	second, _ := newAnnouncementHost(t, laravel.Routes{})
	a, b := catchadmin.From(first.Context()), catchadmin.From(second.Context())
	const path = "/admin/announcements"
	first.GetJSON(path).AssertNotFound() // The plugin is still disabled.
	if a.Application() == nil || b.Application() != nil {
		t.Fatal("only the host serving the request should have an application")
	}

	second.WithContext(func(ctx context.Context) context.Context {
		return context.WithValue(ctx, http.ServerContextKey, &http.Server{Handler: a.Application()})
	}).GetJSON(path).AssertNotFound()
	if b.Application() != nil {
		t.Fatal("accepted another host's HTTP server")
	}
	second.GetJSON(path).AssertNotFound()
	if app := b.Application(); app == nil || catchadmin.From(app.Context(t.Context())) != b {
		t.Fatal("request did not bind the second host's application")
	}
}

func TestEnablingListenerRunsForItsOwnActivation(t *testing.T) {
	var seen []string
	entry := plugin.Entry{Manifest: plugin.Manifest{ID: "archive", Version: "1.0.0"}, Plugin: plugin.Definition{
		Listeners: []plugin.Listener{plugin.ListenAtDispatch(func(ctx context.Context, e plugin.Enabling) error {
			seen = append(seen, e.ID)
			return nil
		})},
	}}
	client, _ := newAnnouncementHost(t, laravel.Routes{}, entry)
	client.Command("catch:plugin:enable announcement").AssertSuccessful()
	client.Command("catch:plugin:disable announcement").AssertSuccessful()
	client.Command("catch:plugin:enable archive").AssertSuccessful()
	client.Command("catch:plugin:enable archive").AssertSuccessful()
	client.Command("catch:plugin:enable announcement").AssertSuccessful()
	if len(seen) != 2 || seen[0] != "archive" || seen[1] != "announcement" {
		t.Fatalf("unexpected activation events: %v", seen)
	}
}

func TestAfterCommitListenerChecksStateAtCallbackTime(t *testing.T) {
	calls := 0
	entry := plugin.Entry{Manifest: plugin.Manifest{ID: "archive", Version: "1.0.0"}, Plugin: plugin.Definition{
		Listeners: []plugin.Listener{plugin.Listen(func(context.Context, announcementChanged) error { calls++; return nil })},
	}}
	client, _ := newAnnouncementHost(t, laravel.Routes{}, entry)
	ctx := db.Outside(client.Context())
	runtime := catchadmin.From(ctx)
	t.Cleanup(func() {
		if err := runtime.Disable(context.WithoutCancel(ctx), "archive"); err != nil {
			t.Error(err)
		}
	})
	for _, enabledAtCommit := range []bool{true, false} {
		before := calls
		err := db.Transaction(ctx, func(tx context.Context) error {
			if err := event.Dispatch(tx, announcementChanged{}); err != nil {
				return err
			}
			if calls != before {
				t.Fatal("listener ran before commit")
			}
			if enabledAtCommit {
				return runtime.Enable(tx, "archive")
			}
			return runtime.Disable(tx, "archive")
		})
		if err != nil {
			t.Fatal(err)
		}
		if calls != 1 {
			t.Fatalf("enabled at commit %t: listener ran %d times", enabledAtCommit, calls)
		}
	}
}

type invocations struct{ commands, events int }

type refreshAnnouncements struct{ calls *invocations }

func (refreshAnnouncements) Name() string        { return "announcement:refresh" }
func (refreshAnnouncements) Description() string { return "Refresh announcements" }
func (cmd refreshAnnouncements) Run(context.Context, *console.Console) error {
	cmd.calls.commands++
	return nil
}

// RefreshDatabase prepares the migrations once per test binary. These hosts share the same schema.
func newAnnouncementHost(t *testing.T, routes laravel.Routes, extra ...plugin.Entry) (*laraveltest.Client, *invocations) {
	t.Helper()
	calls := new(invocations)
	entry := plugin.Entry{
		Manifest: plugin.Manifest{ID: "announcement", Version: "1.0.0", Menus: []plugin.Menu{
			{Name: "AnnouncementList", Title: "Announcements", Path: "/announcements"},
		}},
		Plugin: plugin.Definition{
			Migrations: []db.Migration{{Name: "2026_01_01_000001_create_announcements", Run: func(ctx context.Context) error {
				return schema.Create(ctx, "announcements", func(t *schema.Blueprint) {
					t.ID()
					t.String("title")
				})
			}}},
			Seeders: []laravel.Seeder{{Name: "announcements", Run: func(ctx context.Context) error {
				return db.Table("announcements").Insert(ctx, db.Values{"title": "News"})
			}}},
			Routes: func(router *routing.Router) {
				router.Resource("announcements", routing.Resource{Index: func(r *web.Request) *web.Response {
					if access.Current(r) != nil {
						return api.Fail(errors.New("unexpected identity on a public route"))
					}
					return api.Page(resource.Paginate(r, model.Query[announcement](), resource.Query{}))
				}})
			},
			Commands: []laravel.Command{refreshAnnouncements{calls}},
			Listeners: []plugin.Listener{plugin.ListenAtDispatch(func(context.Context, announcementChanged) error {
				calls.events++
				return nil
			})},
		},
	}
	return testapp.New(t, laravel.Options{
		Packages: []laravel.Package{catchadmin.ServiceProvider(append(extra, entry)...)},
		Routes:   routes,
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.API.Append(web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
				return next(r).WithHeader("X-Host-API", "active")
			}))
		},
	}), calls
}

func TestInspectTableMetadata(t *testing.T) {
	c, _ := newAnnouncementHost(t, laravel.Routes{})
	if err := db.Table("announcements").Insert(c.Context(), db.Values{"title": "private-announcement"}); err != nil {
		t.Fatal(err)
	}
	c.Command("catch:inspect --table=announcements --json").AssertSuccessful().
		AssertOutputContains(`"status":"present"`).AssertOutputContains(`"name":"title"`).
		AssertOutputContains(`"primary":true`).AssertOutputMissing("private-announcement")
	c.Command("catch:inspect --table=nonexistent_table --json").AssertFailed().
		AssertOutputContains("unknown_table").AssertOutputContains(`"status":"missing"`)
}

func TestVerifyModelColumns(t *testing.T) {
	t.Setenv("CATCHADMIN_VERIFY_RUNNING", "")
	c, _ := newAnnouncementHost(t, laravel.Routes{})
	root := t.TempDir()
	config.From(c.Context()).App.BasePath = root
	dir := filepath.Join(root, "plugins/announcement/models")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	model := `package models
import "go.laravel.com/model"
type Announcement struct {
	model.Model
	ID int64
	Title string
	Subtitle string
}`
	if err := os.WriteFile(filepath.Join(dir, "item.go"), []byte(model), 0644); err != nil {
		t.Fatal(err)
	}
	const cmd = "catch:check --verify --plugin=announcement --json"
	c.Command(cmd + " --dry-run").AssertSuccessful().AssertOutputMissing("model_column_missing")
	c.Command(cmd).AssertFailed().AssertOutputContains("model_column_missing").
		AssertOutputContains("plugins/announcement/models/item.go").AssertOutputContains(`"line":7`).
		AssertOutputContains("announcements.subtitle").AssertOutputMissing("migration_pending")
	if exists, err := schema.HasColumn(c.Context(), "announcements", "subtitle"); err != nil || exists {
		t.Fatalf("unexpected column change: %v, %v", exists, err)
	}
}

func TestAnnouncementAcrossHTTPMenuConsoleAndEvents(t *testing.T) {
	t.Setenv("CATCHADMIN_ROUTE_PREFIX", "")
	client, calls := newAnnouncementHost(t, laravel.Routes{
		Web: func(router *routing.Router, _ *config.Config) {
			router.Get("/announcements", func(*web.Request) *web.Response {
				return web.Text("Public announcements")
			})
		},
	})
	ctx := client.Context()
	runtime := catchadmin.From(ctx)
	const url = "/admin/announcements"
	client.Seed("announcements")
	for _, wantEnabled := range []bool{false, true, false, true} {
		cmd := "disable"
		if wantEnabled {
			cmd = "enable"
		}
		client.Command("catch:plugin:" + cmd + " announcement").AssertSuccessful()
		client.Get("/announcements").AssertOK().AssertSee("Public announcements")
		menus, err := runtime.Active(ctx)
		if err != nil {
			t.Fatal(err)
		}
		prevCommands, prevEvents := calls.commands, calls.events
		if err := event.Dispatch(ctx, announcementChanged{}); err != nil {
			t.Fatal(err)
		}
		if wantEnabled {
			client.GetJSON(url).AssertOK().
				AssertJSONPath("code", 200).AssertJSONPath("msg", "ok").
				AssertJSONPath("data.0.title", "News").
				AssertJSONPath("current", 1).
				AssertJSONPath("size", 20).
				AssertJSONPath("total", 1)
			client.Command("announcement:refresh").AssertSuccessful()
			if len(menus) != 1 || menus[0].Menus[0].Name != "AnnouncementList" || calls.commands != prevCommands+1 || calls.events != prevEvents+1 {
				t.Fatalf("enabled contributions: %v, commands %d, events %d", menus, calls.commands, calls.events)
			}
		} else {
			client.GetJSON(url).AssertNotFound().AssertJSONPath("code", 404)
			client.Command("announcement:refresh").AssertFailed()
			if len(menus) != 0 || calls.commands != prevCommands || calls.events != prevEvents {
				t.Fatalf("disabled contributions: %v, commands %d, events %d", menus, calls.commands, calls.events)
			}
		}
	}
	client.GetJSON(client.Route("announcements.index")).AssertOK().AssertHeader("X-Host-API", "active").AssertJSONPath("total", 1)
}

func TestAdminResourceActions(t *testing.T) {
	t.Setenv("CATCHADMIN_ROUTE_PREFIX", "/")
	action := func(name string) web.Handler {
		return func(r *web.Request) *web.Response {
			return api.OK(name + r.PathValue("label"))
		}
	}
	client, _ := newAnnouncementHost(t, laravel.Routes{}, plugin.Entry{
		Manifest: plugin.Manifest{ID: "taxonomy", Version: "1.0.0"},
		Plugin: plugin.Definition{Routes: func(router *routing.Router) {
			router.Resource("labels", routing.Resource{
				Index: action("index"), Store: action("store"), Show: action("show:"),
				Update: action("update:"), Destroy: action("destroy:"),
			})
		}},
	})
	client.Command("catch:plugin:enable taxonomy").AssertSuccessful()
	client.Get("/announcements").AssertNotFound().AssertJSONPath("code", 404)

	const collection = "/labels"
	const member = collection + "/blue"
	client.Get(collection).AssertOK().AssertJSONPath("data", "index")
	client.Post(collection, nil).AssertOK().AssertJSONPath("data", "store")
	client.Get(member).AssertOK().AssertJSONPath("data", "show:blue")
	client.Put(member, nil).AssertOK().AssertJSONPath("data", "update:blue")
	client.Patch(member, nil).AssertOK().AssertJSONPath("data", "update:blue")
	client.Delete(member).AssertOK().AssertJSONPath("data", "destroy:blue")
}

func TestPageParamsJSON(t *testing.T) {
	for input, want := range map[api.PageParams]string{
		{}:           `{}`,
		{Current: 2}: `{"current":2}`,
		{Size: 10}:   `{"size":10}`,
	} {
		got, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("marshal %+v: got %s, want %s", input, got, want)
		}
	}
}

func TestAccessMiddlewareAndScopedAPIResponses(t *testing.T) {
	const prefix = "/ops/panel/"
	t.Setenv("CATCHADMIN_ROUTE_PREFIX", prefix)
	authentications, authorizations := 0, 0
	identity := plugin.Entry{Manifest: plugin.Manifest{ID: "identity", Version: "1.0.0"}}
	policy := plugin.Entry{Manifest: plugin.Manifest{ID: "policy", Version: "1.0.0"}}
	authenticate := web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
		authentications++
		switch token := r.BearerToken(); token {
		case "":
			return web.Abort(http.StatusUnauthorized)
		case "broken":
			return api.Fail(errors.New("private authentication failure"))
		default:
			return next(r.WithContext(access.WithSubject(r, &access.Subject{ID: token})))
		}
	})
	canEdit := web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
		authorizations++
		switch access.Current(r).ID {
		case "fault":
			return api.Fail(errors.New("private authorization failure"))
		case "editor":
			return next(r)
		default:
			return web.Abort(http.StatusForbidden)
		}
	})
	me := func(r *web.Request) *web.Response { return api.OK(access.Current(r).ID) }
	limited := func(*web.Request) *web.Response {
		return web.Fail(&web.Error{Status: 429, Header: http.Header{"Retry-After": {"60"}}})
	}
	notes := plugin.Entry{
		Manifest: plugin.Manifest{
			ID: "notes", Version: "1.0.0", Permissions: []string{"notes.edit"},
			Requires: map[string]string{"identity": "^1.0", "policy": "^1.0"},
		},
		Plugin: plugin.Definition{Routes: func(router *routing.Router) {
			signedIn := router.Middleware(authenticate)
			signedIn.Get("/me", me).Name("me")
			signedIn.Get("/edit", me).Name("edit").Middleware(canEdit)
			router.Get("/reports/limited", limited).Name("reports.throttle")
			router.Get("/invalid", func(*web.Request) *web.Response {
				return api.Fail(&web.InputError{Fields: validation.Errors{
					{Field: "title", Messages: []string{"too long", "already taken"}},
					{Field: "body", Messages: []string{"required"}},
				}})
			}).Name("invalid")
			router.Get("/duplicate", func(*web.Request) *web.Response {
				return api.Fail("title already exists")
			}).Name("duplicate")
			router.Get("/unavailable", func(*web.Request) *web.Response {
				return api.Fail(errors.New("private upstream failure"), http.StatusServiceUnavailable)
			}).Name("unavailable")
			router.Get("/export", func(*web.Request) *web.Response {
				return web.StreamDownload("notes.csv", func(w io.Writer) error { _, err := io.WriteString(w, "id,title\n"); return err })
			}).Name("export")
		}},
	}
	client, _ := newAnnouncementHost(t, laravel.Routes{
		Web: func(router *routing.Router, _ *config.Config) {
			router.Get(prefix+"host-limited", limited).Name("host.limited")
		},
		APIPrefix: "/v2",
		API: func(router *routing.Router, _ *config.Config) {
			router.Get("/limited", limited)
		},
	}, notes, policy, identity)
	client.GetJSON(prefix + "me").AssertNotFound()
	client.GetJSON(prefix + "edit").AssertNotFound()
	if authentications != 0 || authorizations != 0 {
		t.Fatalf("disabled actions ran authentication %d times and authorization %d times", authentications, authorizations)
	}
	client.Command("catch:plugin:enable notes").AssertFailed()
	for _, id := range []string{"identity", "policy", "notes"} {
		client.Command("catch:plugin:enable " + id).AssertSuccessful()
	}
	client.GetJSON(prefix+"me").AssertUnauthorized().AssertJSONPath("code", 401)
	client.GetJSON(prefix+"edit").AssertUnauthorized().AssertJSONPath("code", 401)
	client.GetJSON("/admin/me").AssertNotFound()
	client.Get(prefix+"me").AssertUnauthorized().AssertJSONPath("code", 401)
	viewer := client.WithHeader("Authorization", "Bearer viewer")
	viewer.GetJSON(prefix+"me").AssertOK().AssertJSONPath("data", "viewer")
	viewer.GetJSON(prefix+"edit").AssertForbidden().AssertJSONPath("code", 403)
	client.WithHeader("Authorization", "Bearer editor").GetJSON(prefix+"edit").AssertOK().AssertJSONPath("data", "editor")
	for _, token := range []string{"broken", "fault"} {
		client.WithHeader("Authorization", "Bearer "+token).GetJSON(prefix+"edit").
			AssertStatus(500).AssertJSONPath("code", 500).AssertDontSee("private")
	}
	client.GetJSON(prefix+"reports/limited").AssertStatus(429).AssertHeader("Retry-After", "60").AssertJSONPath("code", 429)
	client.GetJSON(client.Route("reports.throttle")).AssertStatus(429).AssertJSONPath("code", 429)
	client.GetJSON(prefix + "invalid").AssertUnprocessable().AssertExactJSON(map[string]any{
		"code": 422, "msg": "too long",
		"data": map[string][]string{"title": {"too long", "already taken"}, "body": {"required"}},
	})
	client.GetJSON(prefix + "duplicate").AssertOK().
		AssertExactJSON(map[string]any{"code": 400, "msg": "title already exists", "data": nil})
	client.GetJSON(prefix + "unavailable").AssertStatus(503).
		AssertExactJSON(map[string]any{"code": 503, "msg": "服务暂时不可用，请稍后重试", "data": nil})
	client.Get(prefix+"export").AssertOK().AssertHeaderContains("Content-Disposition", "notes.csv").AssertSee("id,title")
	client.GetJSON(prefix+"host-limited").AssertStatus(429).AssertHeader("Retry-After", "60").AssertJSONMissingPath("code")
	client.GetJSON("/v2/limited").AssertStatus(429).AssertHeader("Retry-After", "60").AssertJSONMissingPath("code")
	if authentications != 8 || authorizations != 3 {
		t.Fatalf("authentication calls = %d, want 8; authorization calls = %d, want 3", authentications, authorizations)
	}
	client.Command("catch:plugin:disable policy").AssertFailed()
}
