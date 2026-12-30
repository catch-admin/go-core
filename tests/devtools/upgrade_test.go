package devtools_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.catchadmin.com/catchadmin/plugin"
	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func TestUpgradeContract(t *testing.T) {
	root := t.TempDir()
	const migration = "2026_01_01_000001_create_books"
	source := filepath.Join(root, "plugins/books/database/migrations", migration+".go")
	if err := os.MkdirAll(filepath.Dir(source), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("migration v1"), 0644); err != nil {
		t.Fatal(err)
	}
	entry := contractsPlugin()
	entry.Manifest.Permissions = []string{"books.publish"}
	entry.Plugin.Migrations = []db.Migration{{Name: migration, Run: func(ctx context.Context) error { return nil }}}
	c := newClient(t, root, entry)
	const save = "catch:snapshot --output=releases/v1.json --json"
	const compare = "catch:check:upgrade --from=releases/v1.json --json"
	c.Command(save + " --dry-run").AssertSuccessful().AssertOutputContains(`"create"`)
	c.Command(save).AssertSuccessful().AssertOutputContains(`"created"`)
	c.Command(save).AssertSuccessful().AssertOutputContains(`"unchanged"`)
	c.Command(compare).AssertSuccessful().AssertOutputContains(`"issues":[]`)
	captured := c.Command("catch:snapshot --plugin=books --json").AssertSuccessful().
		AssertOutputContains("books.index").AssertOutputContains(`"core":"` + plugin.ContractVersion + `"`)
	if err := os.WriteFile(filepath.Join(root, "stdout.json"), []byte(captured.Stdout), 0644); err != nil {
		t.Fatal(err)
	}
	c.Command("catch:check:upgrade --from=stdout.json --json").AssertSuccessful()
	c.Command("catch:check:upgrade --json").AssertFailed().AssertOutputContains("missing_snapshot")
	c.Command("catch:check:upgrade --from=plugins/books/database/migrations/" + migration + ".go --json").AssertFailed().AssertOutputContains("invalid_snapshot")
	if err := os.WriteFile(source, []byte("migration v2"), 0644); err != nil {
		t.Fatal(err)
	}
	entry.Manifest.Permissions = nil
	entry.Plugin.Routes = func(router *routing.Router) {
		show := func(*web.Request) *web.Response { return web.NoContent() }
		router.Get("/new-books", show).Name("books.index")
		router.Put("/books/{id}", show).Name("books.update")
	}
	entry.Plugin.Operations[1].Response = struct {
		Count int `json:"count"`
	}{}
	changed := newClient(t, root, entry)
	changed.Command(save).AssertFailed().AssertOutputContains("file_conflict")
	diff := changed.Command(compare).AssertFailed()
	for _, code := range []string{"migration_changed", "permission_removed", "route_removed", "route_changed", "schema_changed"} {
		diff.AssertOutputContains(code)
	}
	newClient(t, root).Command(compare).AssertFailed().AssertOutputContains("plugin_removed")
}

func TestUpgradeRequiresCompleteContracts(t *testing.T) {
	root := t.TempDir()
	entry := contractsPlugin()
	entry.Plugin.Operations = entry.Plugin.Operations[2:]
	c := newClient(t, root, entry)
	snapshot := c.Command("catch:snapshot --json").AssertSuccessful()
	legacy := strings.Replace(snapshot.Stdout, `"response":`, `"unknown":["response"],"response":`, 1)
	if err := os.WriteFile(filepath.Join(root, "partial.json"), []byte(legacy), 0644); err != nil {
		t.Fatal(err)
	}
	c.Command("catch:check:upgrade --from=partial.json --json").AssertFailed().AssertOutputContains("invalid_snapshot")

	c.Command("catch:snapshot --output=complete.json").AssertSuccessful()
	const check = "catch:check:upgrade --from=complete.json --json"
	entry.Plugin.Operations[0].Response = "updated"
	newClient(t, root, entry).Command(check).AssertFailed().AssertOutputContains("schema_changed")
	entry.Plugin.Operations = nil
	newClient(t, root, entry).Command(check).AssertFailed().AssertOutputContains("operation_removed")
}

func TestUpgradeOptionalInput(t *testing.T) {
	root := t.TempDir()
	entry := contractsPlugin()
	entry.Plugin.Operations[2].Body = struct {
		Title string `json:"title"`
	}{}
	newClient(t, root, entry).Command("catch:snapshot --output=before.json").AssertSuccessful()
	const check = "catch:check:upgrade --from=before.json --plugin=books --json"
	entry.Plugin.Operations[2].Body = struct {
		Title string `json:"title"`
		Note  string `json:"note,omitempty"`
	}{}
	newClient(t, root, entry).Command(check).AssertSuccessful()
	entry.Plugin.Operations[2].Body = struct {
		Title string `json:"title"`
		Note  string `json:"note"`
	}{}
	newClient(t, root, entry).Command(check).AssertFailed().AssertOutputContains("schema_changed").AssertOutputContains("body.note")
}

func TestSnapshotPreservesOpenValues(t *testing.T) {
	root := t.TempDir()
	entry := contractsPlugin()
	type option struct {
		Children []option                 `json:"children,omitempty"`
		Payload  *db.JSON[map[string]any] `json:"payload"`
	}
	entry.Plugin.Operations[0].Response = option{}
	c := newClient(t, root, entry)
	c.Command("catch:snapshot --output=release.json").AssertSuccessful()
	c.Command("catch:check:upgrade --from=release.json --json").AssertSuccessful().AssertOutputContains(`"issues":[]`)
}

func TestUpgradeManifestDependencies(t *testing.T) {
	root := t.TempDir()
	base := plugin.Entry{Manifest: plugin.Manifest{ID: "base", Version: "1.0.0"}}
	app := plugin.Entry{Manifest: plugin.Manifest{ID: "app", Version: "1.0.0", Title: "Reader", Core: "^0.1.0", Requires: map[string]string{"base": "^1.0.0"}}}
	newClient(t, root, base, app).Command("catch:snapshot --output=old.json").AssertSuccessful()
	app.Manifest.Core = ">=9"
	app.Manifest.Requires = nil
	app.Manifest.Dependencies = plugin.Dependencies{Plugins: map[string]string{"base": "^1.0.0"}, Backend: map[string]string{"example.org/mod": "v1.0.0"}}
	dir := filepath.Join(root, "plugins/app/web")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"dependencies":{"vue":"3","local":"file:../local","remote":"https://example.org/x.tgz"},"devDependencies":{"private":"4"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	c := newClient(t, root, base, app)
	c.Command("catch:inspect --plugin=app --json").AssertSuccessful().AssertOutputContains(`"title":"Reader"`).AssertOutputContains(`"requires":{"base":"^1.0.0"}`).AssertOutputContains(`"backend":{"example.org/mod":"v1.0.0"}`).AssertOutputContains(`"frontend_dependencies":{"vue":"3"}`).AssertOutputMissing("private")
	c.Command("catch:snapshot --json").AssertSuccessful().AssertOutputContains(`"format":1`).AssertOutputContains(`"requires":{"base":"^1.0.0"}`).AssertOutputMissing("example.org/mod")
	const compare = "catch:check:upgrade --from=old.json --json"
	c.Command(compare).AssertSuccessful().AssertOutputMissing("core_incompatible").AssertOutputMissing("dependency_changed")
	base.Manifest.Version = "2.0.0"
	app.Manifest.Dependencies.Plugins["base"] = "^2.0.0"
	newClient(t, root, base, app).Command(compare).AssertFailed().AssertOutputContains("dependency_incompatible")
}
