package plugin_test

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"maps"
	"slices"
	"strings"
	"testing"

	"go.catchadmin.com/catchadmin/plugin"
)

func TestManifestDependencyCompatibility(t *testing.T) {
	app := entry("app")
	app.Manifest.Core = "legacy value"
	app.Manifest.Requires = map[string]string{"admin": "*"}
	app.Manifest.Dependencies = plugin.Dependencies{Plugins: map[string]string{}, Backend: map[string]string{}}
	catalog, err := plugin.NewCatalog(app, entry("admin"))
	if err != nil {
		t.Fatal(err)
	}
	old, _ := catalog.Lookup("app")
	for _, marshal := range []func(any) ([]byte, error){json.Marshal, func(v any) ([]byte, error) { return jsonv2.Marshal(v) }} {
		data, err := marshal(old.Manifest)
		if err != nil || bytes.Contains(data, []byte(`"dependencies"`)) {
			t.Fatalf("old JSON: %s %v", data, err)
		}
		got, err := plugin.DecodeManifest(bytes.NewReader(data))
		if err != nil || got.Core != app.Manifest.Core || got.Requires["admin"] != "*" {
			t.Fatalf("round trip: %+v %v", got, err)
		}
	}
	if _, err := plugin.DecodeManifest(strings.NewReader(`{"dependencies":{"frontend":{}}}`)); err == nil {
		t.Fatal("unexpected manifest field accepted")
	}
}

func TestPluginDependencyMerge(t *testing.T) {
	app := entry("app")
	app.Manifest.Requires = map[string]string{"admin": " ^1.0.0 ", "system": "*"}
	app.Manifest.Dependencies = plugin.Dependencies{
		Plugins: map[string]string{"admin": "^1.0.0", "media": "*"},
		Backend: map[string]string{"example.com/tools": "v1.2.0"},
	}
	media := entry("media")
	media.Manifest.Permissions = []string{"media.read"}
	app.Manifest.Menus = []plugin.Menu{{Name: "List", Title: "List", Path: "/list", Actions: []plugin.MenuAction{{Title: "View", Permission: "media.read"}}}}
	cat, err := plugin.NewCatalog(app, entry("system"), media, entry("admin"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cat.Dependencies("app"), []string{"admin", "media", "system"}) || len(app.Manifest.Requires) != 2 {
		t.Fatalf("dependency order or mutation: %v %v", cat.IDs(), app)
	}
	clear(app.Manifest.Requires)
	clear(app.Manifest.Dependencies.Backend)
	clear(app.Manifest.Dependencies.Plugins)
	first, _ := cat.Lookup("app")
	clear(first.Manifest.Requires)
	clear(first.Manifest.Dependencies.Backend)
	clear(first.Manifest.Dependencies.Plugins)
	got, _ := cat.Lookup("app")
	if !maps.Equal(got.Manifest.Requires, map[string]string{"admin": "^1.0.0", "system": "*", "media": "*"}) ||
		!maps.Equal(got.Manifest.Dependencies.Plugins, map[string]string{"admin": "^1.0.0", "media": "*"}) ||
		got.Manifest.Dependencies.Backend["example.com/tools"] != "v1.2.0" {
		t.Fatalf("catalog was modified: %+v", got.Manifest)
	}
}

func TestInvalidPluginDependencies(t *testing.T) {
	for _, tc := range []struct{ id, constraint, want string }{
		{"app", "*", "cycle"}, {"missing", "*", "missing plugin"}, {"admin", " ", "empty version"}, {"admin", "^2.0.0", "does not satisfy"},
	} {
		app := entry("app")
		app.Manifest.Dependencies.Plugins = map[string]string{tc.id: tc.constraint}
		if _, err := plugin.NewCatalog(app, entry("admin")); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v", tc, err)
		}
	}
	app, admin := entry("app"), entry("admin")
	app.Manifest.Requires = map[string]string{"admin": "*"}
	admin.Manifest.Dependencies.Plugins = map[string]string{"app": "*"}
	if _, err := plugin.NewCatalog(app, admin); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("mixed cycle: %v", err)
	}
	app.Manifest.Dependencies.Plugins = map[string]string{"admin": "^1.0.0"}
	_, err := plugin.NewCatalog(app, admin)
	for _, part := range []string{"app", "admin", "Requires", "Dependencies.Plugins", "*", "^1.0.0"} {
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Fatalf("missing conflict detail %s: %v", part, err)
		}
	}
}

func TestManifestBackend(t *testing.T) {
	app := entry("app")
	app.Manifest.Requires = map[string]string{"admin": "*"}
	app.Manifest.Dependencies.Backend = map[string]string{"example.com/tools": "v0.0.0-20261126162512-9cd0f54abd47"}
	cat, err := plugin.NewCatalog(app, entry("admin"))
	if err != nil || !slices.Equal(cat.Dependencies("app"), []string{"admin"}) {
		t.Fatalf("backend disrupted Requires: %v", err)
	}
	for name, version := range map[string]string{"go.catchadmin.com/catchadmin": "v0.2.1", "go.laravel.com": "v0.7.0", "plugins": "v1.0.0", "example.org/a": "^1.0.0", "example.org/b": "v1.0", "example.org/c": "v2.0.0"} {
		app.Manifest.Dependencies.Backend = map[string]string{name: version}
		if _, err := plugin.NewCatalog(app, entry("admin")); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("pin %s@%s: %v", name, version, err)
		}
	}
}
