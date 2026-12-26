package plugin_test

import (
	"testing"

	"go.catchadmin.com/catchadmin/plugin"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func publishNotice(*web.Request) *web.Response { return web.NoContent() }

func TestCatalogTracksNamedRoutes(t *testing.T) {
	notices := entry("notices")
	notices.Plugin.Routes = func(r *routing.Router) {
		r.Resource("notices", routing.Resource{Parameter: "item", Show: publishNotice, Update: publishNotice})
		r.Name("notices.").Post("/notices/{item}/publish", publishNotice).Name("publish")
		r.Get("/archive/{month?}", publishNotice).Name("archive")
		r.Match([]string{"VERSION-CONTROL"}, "/versions", publishNotice).Name("versions")
	}
	catalog, err := plugin.NewCatalog(notices)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"notices.show", "notices.update", "notices.publish", "archive", "versions"} {
		if !catalog.HasRoute(name) {
			t.Errorf("missing route %q", name)
		}
	}
	if catalog.HasRoute("publish") || catalog.HasRoute("notices.index") {
		t.Fatal("catalog claimed an unregistered route")
	}
}

func TestCatalogRejectsInvalidRoutes(t *testing.T) {
	for _, tc := range []struct{ name, path string }{
		{"", "/unnamed"},
		{"notices.show", "/other"},
		{"other", "/notices/{id}"},
		{"outside", "/../outside"},
	} {
		notices := entry("notices")
		notices.Plugin.Routes = func(r *routing.Router) {
			r.Get("/notices/{item}", publishNotice).Name("notices.show")
			r.Get(tc.path, publishNotice).Name(tc.name)
		}
		if _, err := plugin.NewCatalog(notices); err == nil {
			t.Errorf("accepted route %q at %q", tc.name, tc.path)
		}
	}
}
