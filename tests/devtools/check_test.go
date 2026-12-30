package devtools_test

import (
	"os"
	"path/filepath"
	"testing"

	"go.catchadmin.com/catchadmin/plugin"
)

func TestCheckPluginPages(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{
		"plugins/news/web/pages/posts/index.vue",
		"plugins/news/web/pages/setting.vue",
		"frontend/src/views/home.vue",
	} {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	c := newClient(t, root, plugin.Entry{Manifest: plugin.Manifest{
		ID: "news", Version: "1.0.0", Permissions: []string{"news.button"},
		Menus: []plugin.Menu{
			{Name: "News", Title: "News", Path: "/news", Children: []plugin.Menu{
				{Name: "Posts", Title: "Posts", Path: "posts", Component: "/plugins/news/posts"},
			}},
			{Name: "Home", Title: "Home", Path: "/home", Component: "/home"},
			{Name: "Help", Title: "Help", Meta: plugin.MenuMeta{Link: "https://example.com"}},
		},
		Settings: []plugin.Setting{{Name: "news", Title: "News", Component: "/plugins/news/setting"}},
	}}, plugin.Entry{Manifest: plugin.Manifest{
		ID: "missing", Version: "1.0.0",
		Menus: []plugin.Menu{{Name: "Missing", Title: "Missing", Path: "/missing", Component: "/plugins/missing/info"}},
	}})
	c.Command("catch:check --plugin=news --json").AssertSuccessful().AssertOutputContains(`"components":3`)
	c.Command("catch:check --json").AssertExitCode(1).AssertOutputContains("missing_component").
		AssertOutputContains("plugins/missing/web/pages/info")
	c.Command("catch:check --plugin=unknown --json").AssertFailed().AssertOutputContains("unknown_plugin")
}

func TestCheckPluginBackend(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "plugins/news"), 0755); err != nil {
		t.Fatal(err)
	}
	importFile := filepath.Join(root, "plugins/news/tagged_test.go")
	if err := os.WriteFile(importFile, []byte("//go:build windows\n\npackage news\nimport _ \"example.org/tool\""), 0644); err != nil {
		t.Fatal(err)
	}
	c := newClient(t, root, plugin.Entry{Manifest: plugin.Manifest{
		ID: "news", Version: "1.0.0", Dependencies: plugin.Dependencies{Backend: map[string]string{"example.org/lib": "v1.0.0"}},
	}}, plugin.Entry{Manifest: plugin.Manifest{ID: "legacy", Version: "1.0.0"}})
	c.Command("catch:check --plugin=legacy --json").AssertSuccessful()
	c.Command("catch:check --plugin=news --json").AssertFailed().AssertOutputContains("invalid_backend_dependency").AssertOutputContains("tagged_test.go imports example.org/tool")
	if err := os.WriteFile(importFile, []byte("package news\nimport _ \"example.org/lib/pkg\""), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "plugins/go.mod"), []byte("module plugins\ngo 1.27\nrequire example.org/lib v1.1.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	c.Command("catch:check --plugin=news --json").AssertFailed().AssertOutputContains("dependency conflict").AssertOutputContains("plugins/go.mod")
}

func TestCheckComponentLoaderKeys(t *testing.T) {
	for _, tc := range []struct {
		base, key string
	}{
		{"plugins/news/web/pages/post", "/plugins/news/post"},
		{"frontend/src/views/home", "/home"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			entry := plugin.Entry{Manifest: plugin.Manifest{ID: "news", Version: "1.0.0", Menus: []plugin.Menu{
				{Name: "Page", Title: "Page", Path: "/page", Component: tc.key + "/index"},
			}}}
			inspectHost(t, map[string]string{tc.base + "/index.vue": ""}, entry).
				Command("catch:check --json").AssertFailed().AssertOutputContains("missing_component")
			inspectHost(t, map[string]string{tc.base + "/index/index.vue": ""}, entry).
				Command("catch:check --json").AssertSuccessful()
			entry.Manifest.Menus[0].Component = tc.key
			inspectHost(t, map[string]string{tc.base + ".vue": "", tc.base + "/index.vue": ""}, entry).
				Command("catch:check --json").AssertFailed().AssertOutputContains("duplicate_component")
		})
	}
}

func TestCheckComponentLoaderMergesRawPaths(t *testing.T) {
	entry := plugin.Entry{Manifest: plugin.Manifest{ID: "news", Version: "1.0.0", Menus: []plugin.Menu{
		{Name: "Page", Title: "Page", Path: "/page", Component: "/plugins/news/post"},
	}}}
	const host = "frontend/src/views/plugins/news/post.vue"
	const page = "plugins/news/web/pages/post"
	inspectHost(t, map[string]string{host: "", page + ".vue": ""}, entry).
		Command("catch:check --json").AssertSuccessful()
	inspectHost(t, map[string]string{host: "", page + "/index.vue": ""}, entry).
		Command("catch:check --json").AssertFailed().AssertOutputContains("duplicate_component")
	entry.Manifest.Menus[0].Component += "/INDEX"
	inspectHost(t, map[string]string{page + "/index.vue": ""}, entry).
		Command("catch:check --json").AssertFailed().AssertOutputContains("missing_component")
}
