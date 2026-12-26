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
