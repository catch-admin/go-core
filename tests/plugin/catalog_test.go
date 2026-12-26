package plugin_test

import (
	"slices"
	"strings"
	"testing"

	"go.catchadmin.com/catchadmin/plugin"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/routing"
)

func entry(id string) plugin.Entry {
	return plugin.Entry{Manifest: plugin.Manifest{ID: id, Version: "1.2.0", Core: ">=0.1.0 <0.2.0"}}
}

func TestCatalogOrdersDeclaredDependencies(t *testing.T) {
	a, b, c := entry("articles"), entry("billing"), entry("customers")
	a.Manifest.Requires = map[string]string{"billing": "^1.0.0"}
	a.Manifest.Menus = []plugin.Menu{{
		Name: "Articles", Title: "Articles", Path: "/articles",
		Actions: []plugin.MenuAction{{Title: "Publish", Permission: "b.publish"}},
	}}
	b.Manifest.Requires = map[string]string{"customers": "*"}
	b.Manifest.Permissions = []string{"b.publish"}
	for _, input := range [][]plugin.Entry{{a, b, c}, {c, b, a}} {
		catalog, err := plugin.NewCatalog(input...)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, installed := range catalog.Entries() {
			ids = append(ids, installed.Manifest.ID)
		}
		if !slices.Equal(ids, []string{"customers", "billing", "articles"}) {
			t.Fatalf("order = %v", ids)
		}
		if deps := catalog.Dependencies("articles"); !slices.Equal(deps, []string{"billing"}) {
			t.Fatalf("dependencies = %v", deps)
		}
		if catalog.PermissionOwner("b.publish") != "billing" || catalog.PermissionOwner("unknown") != "" {
			t.Fatal("permission ownership must follow the declaration")
		}
	}
}

func TestCatalogChoosesTheSmallestReadyID(t *testing.T) {
	a, b, c := entry("a"), entry("b"), entry("c")
	a.Manifest.Requires = map[string]string{"b": "^1.0.0"}
	b.Manifest.Version = "v1.2.0"
	catalog, err := plugin.NewCatalog(c, a, b)
	if err != nil {
		t.Fatal(err)
	}
	if got := catalog.IDs(); !slices.Equal(got, []string{"b", "a", "c"}) {
		t.Fatalf("registration order = %v", got)
	}
}

func TestCatalogMenuPaths(t *testing.T) {
	docs := entry("docs")
	docs.Manifest.Menus = []plugin.Menu{{
		Name: "Tools", Path: "/tools", Title: "Tools",
		Children: []plugin.Menu{{Name: "Guide", Title: "Guide", Path: "guide", Component: "/guide"}},
	}}
	if _, err := plugin.NewCatalog(docs); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, component, want string }{
		{"guide?tab=1", "/guide", "invalid path"},
		{"//example.com", "/guide", "invalid path"},
		{"guide", "https://example.com", "invalid component"},
		{"guide", "guide", "invalid component"},
		{"/tools", "/guide", "menu path"},
	} {
		child := &docs.Manifest.Menus[0].Children[0]
		child.Path, child.Component = tc.path, tc.component
		if _, err := plugin.NewCatalog(docs); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("path %q component %q: got %v, want %q", tc.path, tc.component, err, tc.want)
		}
	}
}

func TestCatalogPermissionMenus(t *testing.T) {
	base, addon := entry("base"), entry("addon")
	base.Manifest.Menus = []plugin.Menu{{
		Name: "Tools", Title: "Tools", Path: "/tools",
		Children: []plugin.Menu{{Name: "Config", Title: "Config", Path: "config", Component: "/config"}},
	}}
	addon.Manifest.Requires = map[string]string{"base": "*"}
	addon.Manifest.Permissions = []string{"addon.read"}
	addon.Manifest.PermissionMenus = map[string]string{"addon.read": "Config"}
	catalog, err := plugin.NewCatalog(addon, base)
	if err != nil {
		t.Fatal(err)
	}
	delete(addon.Manifest.PermissionMenus, "addon.read")
	got, _ := catalog.Lookup("addon")
	if got.Manifest.PermissionMenus["addon.read"] != "Config" || catalog.PermissionOwner("addon.read") != "addon" {
		t.Fatal("lost menu binding or permission ownership")
	}
	delete(got.Manifest.PermissionMenus, "addon.read")
	addon, _ = catalog.Lookup("addon")
	if addon.Manifest.PermissionMenus["addon.read"] != "Config" {
		t.Fatal("mutable permission menus escaped catalog")
	}
	for _, tc := range []struct {
		edit func(*plugin.Manifest)
		want string
	}{
		{func(m *plugin.Manifest) { m.Requires = nil }, "explicit dependency on base"},
		{func(m *plugin.Manifest) { m.Permissions = nil }, "must declare permission"},
		{func(m *plugin.Manifest) { m.PermissionMenus["addon.read"] = "Missing" }, "page named"},
		{func(m *plugin.Manifest) { m.PermissionMenus["addon.read"] = "Tools" }, "page named"},
		{func(m *plugin.Manifest) {
			m.Menus = []plugin.Menu{{Name: "Other", Title: "Other", Path: "/other",
				Actions: []plugin.MenuAction{{Title: "Read", Permission: "addon.read"}}}}
		}, "already appears"},
	} {
		bad := addon.Clone()
		tc.edit(&bad.Manifest)
		if _, err := plugin.NewCatalog(base, bad); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("got %v, want %q", err, tc.want)
		}
	}
}

func TestCatalogLinkedMenus(t *testing.T) {
	m, err := plugin.DecodeManifest(strings.NewReader(`{
		"id":"docs","version":"1.0.0","menus":[
			{"name":"Help","title":"Help","meta":{"link":"https://example.com/help"}},
			{"name":"News","title":"News","meta":{"link":"https://example.com/news"}},
			{"name":"Report","title":"Report","path":"/outside/iframe/report","isIframe":true,
			 "meta":{"link":"https://example.com/report","showBadge":true}}
		]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.NewCatalog(plugin.Entry{Manifest: m}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		edit func(*plugin.Menu)
	}{
		{"credentials", func(n *plugin.Menu) { n.Meta.Link = "https://user:secret@example.com" }},
		{"unsafe scheme", func(n *plugin.Menu) { n.Meta.Link = "javascript:alert(1)" }},
		{"external route", func(n *plugin.Menu) { n.Path = "/help" }},
		{"missing iframe path", func(n *plugin.Menu) { n.IsIframe = true }},
		{"component", func(n *plugin.Menu) { n.Component = "/help" }},
		{"children", func(n *plugin.Menu) { n.Children = []plugin.Menu{{Name: "Sub", Title: "Sub", Path: "sub"}} }},
		{"duplicate path", func(n *plugin.Menu) { n.IsIframe, n.Path = true, m.Menus[2].Path }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := m
			bad.Menus = slices.Clone(m.Menus)
			tc.edit(&bad.Menus[0])
			if _, err := plugin.NewCatalog(plugin.Entry{Manifest: bad}); err == nil {
				t.Fatal("invalid linked menu accepted")
			}
		})
	}
}

func TestCatalogReportsFaultyContributions(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(a, b *plugin.Entry)
		want string
	}{
		{"id", func(a, b *plugin.Entry) { a.Manifest.ID = "Bad/ID" }, "ID"},
		{"strict version", func(a, b *plugin.Entry) { a.Manifest.Version = "1.2" }, "version"},
		{"duplicate plugin", func(a, b *plugin.Entry) { a.Manifest.ID = b.Manifest.ID }, "duplicate"},
		{"duplicate route name", func(a, b *plugin.Entry) {
			a.Plugin.Routes = func(r *routing.Router) { r.Post("/publish", publishNotice).Name("publish") }
			b.Plugin.Routes = func(r *routing.Router) { r.Post("/other", publishNotice).Name("publish") }
		}, `route "publish" belongs to both a and b`},
		{"core version", func(a, b *plugin.Entry) { a.Manifest.Core = ">=2.0.0" }, "requires core"},
		{"dependency version", func(a, b *plugin.Entry) { a.Manifest.Requires = map[string]string{"b": "^2.0.0"} }, "requires b"},
		{"missing dependency", func(a, b *plugin.Entry) { a.Manifest.Requires = map[string]string{"absent": "*"} }, "missing plugin absent"},
		{"cycle", func(a, b *plugin.Entry) {
			a.Manifest.Requires = map[string]string{"b": "*"}
			b.Manifest.Requires = map[string]string{"a": "*"}
		}, "a -> b -> a"},
		{"foreign menu action permission", func(a, b *plugin.Entry) {
			b.Manifest.Permissions = []string{"p"}
			a.Manifest.Menus = []plugin.Menu{{
				Name: "board", Title: "Board", Path: "/board",
				Actions: []plugin.MenuAction{{Title: "Publish", Permission: "p"}},
			}}
		}, "explicit dependency on b"},
		{"foreign route permission", func(a, b *plugin.Entry) {
			b.Manifest.Permissions = []string{"publish"}
			a.Plugin.Routes = func(r *routing.Router) { r.Post("/publish", publishNotice).Name("publish") }
		}, "explicit dependency on b"},
		{"undeclared permission title", func(a, b *plugin.Entry) {
			a.Manifest.PermissionTitles = map[string]string{"other.read": "Read"}
		}, "other.read"},
		{"blank permission title", func(a, b *plugin.Entry) {
			a.Manifest.Permissions = []string{"a.read"}
			a.Manifest.PermissionTitles = map[string]string{"a.read": " "}
		}, "a.read"},
		{"duplicate key", func(a, b *plugin.Entry) {
			a.Manifest.Permissions = []string{"read"}
			b.Manifest.Permissions = []string{"read"}
		}, "read"},
		{"menu action reference", func(a, b *plugin.Entry) {
			a.Manifest.Menus = []plugin.Menu{{Name: "board", Path: "/board", Title: "Board", Actions: []plugin.MenuAction{{Title: "Edit", Permission: "undeclared"}}}}
		}, "undeclared"},
		{"reserved command", func(a, b *plugin.Entry) {
			a.Plugin.Commands = []laravel.Command{&reportCommand{name: "catch:plugin:disable"}}
		}, "catch:plugin:disable"},
		{"missing listener", func(a, b *plugin.Entry) { a.Plugin.Listeners = []plugin.Listener{plugin.Listen[int](nil)} }, "no callback"},
		{"missing migration callback", func(a, b *plugin.Entry) {
			a.Plugin.Migrations = []db.Migration{{Name: "schema"}}
		}, `migration "schema" has no Run`},
		{"missing seeder callback", func(a, b *plugin.Entry) {
			a.Plugin.Seeders = []laravel.Seeder{{Name: "settings"}}
		}, `seeder "settings" has no Run`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := entry("a"), entry("b")
			tc.edit(&a, &b)
			_, err := plugin.NewCatalog(a, b)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCatalogClonesMutableMetadataInBothDirections(t *testing.T) {
	a, b := entry("a"), entry("b")
	a.Manifest.Permissions = []string{"a.edit"}
	a.Manifest.PermissionTitles = map[string]string{"a.edit": "Edit"}
	a.Manifest.Menus = []plugin.Menu{{Name: "home", Title: "Home", Path: "/home", Children: []plugin.Menu{{Name: "edit", Path: "/edit", Title: "Edit", Actions: []plugin.MenuAction{{Title: "Save", Permission: "a.edit"}}}}}}
	a.Manifest.Requires = map[string]string{"b": "*"}
	c, err := plugin.NewCatalog(a, b)
	if err != nil {
		t.Fatal(err)
	}
	a.Manifest.PermissionTitles["a.edit"] = "changed"
	a.Manifest.Menus[0].Children[0].Actions[0].Title = "changed"
	e, _ := c.Lookup("a")
	e.Manifest.Requires["b"] = "wrong"
	if e.Manifest.PermissionTitles["a.edit"] != "Edit" {
		t.Fatal("catalog retained shared permission titles")
	}
	e.Manifest.PermissionTitles["a.edit"] = "wrong"
	e.Manifest.Permissions[0] = "wrong"
	items := c.Entries()
	items[1].Manifest.Menus[0].Children[0].Actions[0].Title = "again"
	deps := c.Dependencies("a")
	deps[0] = "wrong"
	c.IDs()[0] = "wrong"
	active := c.Manifests(map[string]bool{"a": true, "b": true})
	if len(active) != 2 || active[0].ID != "b" || active[1].ID != "a" {
		t.Fatalf("manifest order = %v", active)
	}
	active[1].Menus[0].Children[0].Actions[0].Title = "changed"
	if manifests := c.Manifests(map[string]bool{"a": true}); len(manifests) != 1 || manifests[0].ID != "a" {
		t.Fatalf("selected manifests = %v", manifests)
	}
	e, _ = c.Lookup("a")
	if e.Manifest.PermissionTitles["a.edit"] != "Edit" {
		t.Fatal("mutable permission titles escaped catalog")
	}
	if e.Manifest.Permissions[0] != "a.edit" || e.Manifest.Requires["b"] != "*" || e.Manifest.Menus[0].Children[0].Actions[0].Title != "Save" || c.Dependencies("a")[0] != "b" {
		t.Fatal("metadata escaped immutable catalog")
	}
}

func TestDecodeManifest(t *testing.T) {
	m, err := plugin.DecodeManifest(strings.NewReader(`{
		"id":"content","version":"2.0.0","permissions":["content.read"],
		"title":"内容管理","description":"管理文章和栏目。",
		"menus":[{"name":"content","path":"/content","title":"Content","actions":[{"title":"Read","permission":"content.read"}]}]
	}`))
	if err != nil || m.ID != "content" || m.Title != "内容管理" || m.Description != "管理文章和栏目。" {
		t.Fatalf("decode: %v %+v", err, m)
	}
	if len(m.Menus) != 1 || !slices.Equal(m.Menus[0].Actions, []plugin.MenuAction{{Title: "Read", Permission: "content.read"}}) {
		t.Fatalf("menus = %+v", m.Menus)
	}
	for _, s := range []string{
		`{"unknown":true}`, `{}{}`, `{"`, `null`, `{"id":"a","id":"b"}`,
		`{"menus":[{"unknown":true}]}`,
	} {
		if _, err := plugin.DecodeManifest(strings.NewReader(s)); err == nil {
			t.Fatalf("accepted manifest %s", s)
		}
	}
}

func TestCatalogSettingTabs(t *testing.T) {
	a, b := entry("alpha"), entry("beta")
	tab := plugin.Setting{Name: "alerts", Title: "告警", Component: "/plugins/alpha/setting", Sort: 10}
	a.Manifest.Settings = []plugin.Setting{tab}
	c, err := plugin.NewCatalog(a)
	if err != nil {
		t.Fatal(err)
	}
	a.Manifest.Settings[0].Name = "other"
	if got, _ := c.Lookup("alpha"); got.Manifest.Settings[0] != tab {
		t.Fatal("catalog retained caller's setting slice")
	}
	for _, path := range []string{"", "/plugins/beta/setting", "/plugins/alpha/../beta", "/plugins/alpha/edit?tab=1", "//outside"} {
		a.Manifest.Settings[0] = tab
		a.Manifest.Settings[0].Component = path
		if _, err := plugin.NewCatalog(a); err == nil {
			t.Errorf("accepted invalid component %q", path)
		}
	}
	a.Manifest.Settings[0] = tab
	b.Manifest.Settings = []plugin.Setting{{Name: "alerts", Title: "告警", Component: "/plugins/beta/setting"}}
	if _, err := plugin.NewCatalog(a, b); err == nil || !strings.Contains(err.Error(), "setting") {
		t.Fatalf("duplicate setting: %v", err)
	}
}
