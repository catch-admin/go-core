package lifecycle_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"

	"go.catchadmin.com/catchadmin/internal/lifecycle"
	"go.catchadmin.com/catchadmin/plugin"
	"go.catchadmin.com/catchadmin/tests/testapp"
)

func dependencyChain(t *testing.T, ids ...string) *lifecycle.Manager {
	t.Helper()
	var entries []plugin.Entry
	for i, id := range ids {
		m := plugin.Manifest{ID: id, Version: "1.0.0"}
		if i > 1 {
			m.Dependencies.Plugins = map[string]string{ids[i-1]: "*"}
		} else if i > 0 {
			m.Requires = map[string]string{ids[i-1]: "*"}
		}
		entries = append(entries, plugin.Entry{Manifest: m})
	}
	catalog, err := plugin.NewCatalog(entries...)
	if err != nil {
		t.Fatal(err)
	}
	return lifecycle.New(catalog)
}

func TestCatalogReservesLifecycleRegistrations(t *testing.T) {
	check := func(name string, definition plugin.Definition) {
		t.Helper()
		_, err := plugin.NewCatalog(plugin.Entry{
			Manifest: plugin.Manifest{ID: "example", Version: "1.0.0"},
			Plugin:   definition,
		})
		if err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "core") {
			t.Fatalf("expected a conflict with core for %q, got %v", name, err)
		}
	}
	for _, command := range dependencyChain(t).Commands() {
		check(command.Name(), plugin.Definition{Commands: []laravel.Command{command}})
	}
	for _, migration := range lifecycle.Migrations {
		check(migration.Name, plugin.Definition{Migrations: []db.Migration{migration}})
	}
}

func TestCommandsRespectDependenciesAndRetainState(t *testing.T) {
	manager := dependencyChain(t, "catalog", "shop", "reports")
	client := testapp.New(t, laravel.Options{
		Migrations: lifecycle.Migrations,
		Commands:   manager.Commands(),
	})
	ctx := client.Context()
	client.Command("catch:plugin:list").AssertSuccessful().AssertOutputContains("disabled")
	client.Command("catch:plugin:enable").AssertExitCode(2)
	client.Command("catch:plugin:enable unknown").AssertFailed().AssertErrorOutputContains(`unknown plugin "unknown"`)
	client.Command("catch:plugin:enable catalog unexpected").AssertFailed().AssertErrorOutputContains("does not accept a setup argument")
	client.Command("catch:plugin:enable reports").AssertFailed()
	for _, id := range []string{"catalog", "shop", "reports"} {
		client.Command("catch:plugin:enable " + id).AssertSuccessful()
		client.Command("catch:plugin:enable " + id).AssertSuccessful()
	}
	fresh := dependencyChain(t, "catalog", "shop", "reports")
	got, err := fresh.List(ctx)
	if err != nil || len(got) != 3 {
		t.Fatalf("restored list: %v, %v", got, err)
	}
	for i, id := range []string{"catalog", "reports", "shop"} {
		if got[i].ID != id || !got[i].Enabled {
			t.Fatalf("unexpected plugin status: %+v", got[i])
		}
	}
	if blocked := got[0].Restriction; blocked == nil || blocked.Code != plugin.ActiveDependents || !slices.Equal(blocked.Plugins, []string{"reports", "shop"}) {
		t.Fatalf("catalog restriction: %v", blocked)
	}
	if err := fresh.Disable(ctx, "catalog"); err == nil || !strings.Contains(err.Error(), "reports, shop") {
		t.Fatalf("expected both blocking dependents, got %v", err)
	}
	for _, id := range []string{"reports", "shop", "catalog"} {
		client.Command("catch:plugin:disable " + id).AssertSuccessful()
		client.Command("catch:plugin:disable " + id).AssertSuccessful()
		enabled, err := manager.Enabled(ctx, id)
		if enabled || err != nil {
			t.Fatalf("disabled %s: %t, %v", id, enabled, err)
		}
	}
}

func TestEnableWithEmptySetupRequiresExplicitInitialization(t *testing.T) {
	calls := 0
	catalog, err := plugin.NewCatalog(plugin.Entry{
		Manifest: plugin.Manifest{ID: "archive", Version: "1.0.0"},
		Plugin: plugin.Definition{BeforeEnable: func(_ context.Context, setup string) error {
			calls++
			if setup != "" {
				t.Errorf("unexpected setup %q", setup)
			}
			return nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	manager := lifecycle.New(catalog)
	client := testapp.New(t, laravel.Options{Migrations: lifecycle.Migrations, Commands: manager.Commands()})
	if _, ok := errors.AsType[*plugin.ConflictError](manager.Enable(client.Context(), "archive")); !ok {
		t.Fatal("expected a setup conflict")
	}
	client.Command("catch:plugin:enable archive").AssertSuccessful()
	if err := manager.Enable(client.Context(), "archive"); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("setup ran %d times, want 1", calls)
	}
}

func TestPluginChangesReadCurrentMarkersAndPreserveRequestSnapshot(t *testing.T) {
	client := testapp.New(t, laravel.Options{Migrations: lifecycle.Migrations})
	ctx := client.Context()
	manager := dependencyChain(t, "catalog", "reports")
	if err := manager.Enable(ctx, "catalog"); err != nil {
		t.Fatal(err)
	}
	request, enabled, err := manager.ForRequest(ctx, "catalog")
	if err != nil || !enabled {
		t.Fatalf("catalog route: enabled = %t, err = %v", enabled, err)
	}
	if err := manager.Enable(ctx, "reports"); err != nil {
		t.Fatal(err)
	}
	err = manager.Disable(request, "catalog")
	if _, ok := errors.AsType[*plugin.ConflictError](err); !ok {
		t.Fatalf("expected a conflict with the new dependent, got %v", err)
	}
	active, err := manager.Active(request)
	if err != nil || !active["catalog"] || active["reports"] {
		t.Fatalf("request snapshot changed: %v, err = %v", active, err)
	}
}

func TestNewDependencyAppliesToAnAlreadyEnabledPlugin(t *testing.T) {
	client := testapp.New(t, laravel.Options{Migrations: lifecycle.Migrations})
	ctx := client.Context()
	old := dependencyChain(t, "reports")
	if err := old.Enable(ctx, "reports"); err != nil {
		t.Fatal(err)
	}

	current := dependencyChain(t, "storage", "catalog", "reports")
	check := func(want bool) {
		t.Helper()
		enabled, err := current.Enabled(ctx, "reports")
		if err != nil || enabled != want {
			t.Fatalf("runtime state: got %t, want %t, err %v", enabled, want, err)
		}
		states, err := current.List(ctx)
		if err != nil || len(states) != 3 || states[1].ID != "reports" || states[1].Enabled != want {
			t.Fatalf("management state: %v, %v", states, err)
		}
	}
	check(false)
	if err := current.Enable(ctx, "reports"); err == nil || !strings.Contains(err.Error(), "catalog, storage") {
		t.Fatalf("expected the new prerequisites, got %v", err)
	}
	if err := current.Enable(ctx, "storage"); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := current.Enable(ctx, "catalog"); err != nil {
		t.Fatal(err)
	}
	check(true)
}

func TestPluginStateIsSharedAcrossConnections(t *testing.T) {
	client := testapp.SharedDatabase(t, laravel.Options{Migrations: lifecycle.Migrations})
	url := config.From(client.Context()).Database.URL
	// Separate pools can commit outside RefreshDatabase's rollback-only transaction.
	open := func() context.Context {
		conn, err := db.Open(db.Config{URL: url}, testapp.Drivers()...)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn.Context(client.Context())
	}
	first, second := open(), open()
	a, b := dependencyChain(t, "calendar"), dependencyChain(t, "calendar")
	if err := a.Enable(first, "calendar"); err != nil {
		t.Fatal(err)
	}
	if enabled, err := b.Enabled(second, "calendar"); err != nil || !enabled {
		t.Fatalf("second connection read enabled = %t, err = %v", enabled, err)
	}
	if err := b.Disable(second, "calendar"); err != nil {
		t.Fatal(err)
	}
	if enabled, err := a.Enabled(first, "calendar"); err != nil || enabled {
		t.Fatalf("first connection read enabled = %t, err = %v", enabled, err)
	}
}

func TestInstallPluginPreservesStateQueryError(t *testing.T) {
	client := testapp.New(t, laravel.Options{Migrations: lifecycle.Migrations})
	ctx, cancel := context.WithCancel(client.Context())
	cancel()
	_, _, err := dependencyChain(t, "article").InstallPlugin(ctx, "article")
	if !errors.Is(err, context.Canceled) || err.Error() != "cannot read plugin state, check the connection and run catch:install first" {
		t.Fatalf("expected a safe diagnostic for the cancelled state query: %v", err)
	}
}

func TestInstallPluginSeesChangesMadeBySetup(t *testing.T) {
	ctx := testapp.New(t, laravel.Options{Migrations: lifecycle.Migrations}).Context()
	var manager *lifecycle.Manager
	catalog, err := plugin.NewCatalog(
		plugin.Entry{Manifest: plugin.Manifest{ID: "catalog", Version: "1.0.0"},
			Plugin: plugin.Definition{BeforeEnable: func(ctx context.Context, _ string) error {
				return manager.Enable(ctx, "storage")
			}}},
		plugin.Entry{Manifest: plugin.Manifest{ID: "storage", Version: "1.0.0"}},
		plugin.Entry{Manifest: plugin.Manifest{ID: "reports", Version: "1.0.0",
			Requires: map[string]string{"catalog": "*", "storage": "*"}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	manager = lifecycle.New(catalog)
	_, enabled, err := manager.InstallPlugin(ctx, "reports")
	if err != nil || !slices.Equal(enabled, []string{"catalog", "reports"}) {
		t.Fatalf("enabled %v, err %v", enabled, err)
	}
}

func TestInstallPluginScopesMigrationsAndRollsBackActivation(t *testing.T) {
	client := testapp.SharedDatabase(t, laravel.Options{Migrations: lifecycle.Migrations})
	conn, err := db.Open(db.Config{URL: config.From(client.Context()).Database.URL}, testapp.Drivers()...)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := conn.Context(client.Context())
	var calls []string
	migrationErr := errors.New("private migration detail")
	enableErr := errors.New("private initialization detail")
	makeEntry := func(id, migration, dependency string) plugin.Entry {
		manifest := plugin.Manifest{ID: id, Version: "1.0.0"}
		if dependency != "" {
			manifest.Requires = map[string]string{dependency: "*"}
		}
		return plugin.Entry{Manifest: manifest, Plugin: plugin.Definition{
			Migrations: []db.Migration{{Name: migration, Run: func(context.Context) error {
				calls = append(calls, id)
				if id == "publisher" {
					return migrationErr
				}
				return nil
			}}},
			BeforeEnable: func(context.Context, string) error {
				if id == "article" {
					return enableErr
				}
				return nil
			},
		}}
	}
	catalog, err := plugin.NewCatalog(makeEntry("article", "install_a", "publisher"), makeEntry("publisher", "install_b", "author"), makeEntry("author", "install_c", ""), makeEntry("other", "install_d", ""))
	if err != nil {
		t.Fatal(err)
	}
	m := lifecycle.New(catalog)
	defer func() {
		if _, err := db.Table("catchadmin_plugins").WhereIn("plugin_id", catalog.IDs()).Delete(ctx); err != nil {
			t.Error(err)
		}
		if _, err := db.Table("migrations").WhereIn("migration", []string{"install_a", "install_b", "install_c", "install_d"}).Delete(ctx); err != nil {
			t.Error(err)
		}
	}()
	if err := m.EnableWith(ctx, "author", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.InstallPlugin(ctx, "article"); !errors.Is(err, migrationErr) || !slices.Equal(calls, []string{"author", "publisher"}) {
		t.Fatalf("expected migration failure: %v %v", err, calls)
	} else if err.Error() != "migration failed for publisher. Check migration status before retrying" {
		t.Fatalf("unexpected migration diagnostic: %v", err)
	}
	migrationErr = nil
	if _, _, err := m.InstallPlugin(ctx, "article"); !errors.Is(err, enableErr) || !slices.Equal(calls, []string{"author", "publisher", "publisher", "article"}) {
		t.Fatalf("expected activation failure: %v %v", err, calls)
	} else if err.Error() != "cannot enable article. Check initialization and permissions, then retry" {
		t.Fatalf("unexpected activation diagnostic: %v", err)
	}
	if active, err := m.Active(ctx); err != nil || !active["author"] || len(active) != 1 {
		t.Fatalf("partial activation: %v %v", active, err)
	}
	enableErr = nil
	migrations, enabled, err := m.InstallPlugin(ctx, "article")
	if err != nil || len(migrations) != 0 || !slices.Equal(enabled, []string{"publisher", "article"}) {
		t.Fatalf("retry: %v %v %v", migrations, enabled, err)
	}
	if migrations, enabled, err := m.InstallPlugin(ctx, "article"); err != nil || len(migrations)+len(enabled) != 0 {
		t.Fatalf("repeat: %v %v %v", migrations, enabled, err)
	}
}
