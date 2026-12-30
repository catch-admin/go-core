// Package verify checks a host project against its registered plugins and API contracts.
package verify

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/web"

	"go.catchadmin.com/catchadmin/internal/devtools/contract"
	"go.catchadmin.com/catchadmin/internal/devtools/inspect"
	"go.catchadmin.com/catchadmin/internal/devtools/project"
	"go.catchadmin.com/catchadmin/internal/devtools/report"
	"go.catchadmin.com/catchadmin/plugin"
)

type Check struct {
	contract.Selection
	Full bool
	Env  []string
}

func (check *Check) Run(ctx context.Context, r *report.Report) {
	if r.DryRun && !check.Full {
		r.Fail("invalid_filter", "", "--dry-run requires --verify.")
		return
	}
	root := config.From(ctx).App.BasePath
	index := make(inspect.HandlerIndex)
	src := &inspect.Source{FS: os.DirFS(root), Report: r}
	contracts := check.Build(r)
	pages := vuePages(src.FS)
	// A provider may be outside the --plugin selection.
	providers := make(map[string][]string)
	for _, entry := range check.Catalog.Entries() {
		for _, mw := range entry.Plugin.MiddlewareContracts {
			if mw.Authentication || mw.Authorization {
				name := web.Stack{mw.Middleware}.Names()[0]
				providers[name] = append(providers[name], entry.Manifest.ID)
			}
		}
	}

	counts := struct {
		Plugins      int           `json:"plugins"`
		Routes       int           `json:"routes"`
		Components   int           `json:"components"`
		Verification *verification `json:"verification,omitempty"`
	}{Plugins: len(contracts)}
	for _, item := range contracts {
		entry, routes := item.Entry, item.Routes
		counts.Routes += len(routes)
		file := inspect.EntryFile(root, entry.Manifest.ID)
		if err := project.CheckBackend(ctx, root, entry.Manifest.ID, entry.Manifest.Dependencies.Backend, check.Env); err != nil {
			r.Fail("invalid_backend_dependency", file, err.Error())
		}
		for _, route := range routes {
			check.routeAccess(entry, route, providers, file, r)
			if source := index.Handler(root, route.Handler); source.Authorization {
				r.Warn("handler_authorization", source.Path, route.Name+" checks access in the handler. Verify it with an HTTP test.")
			}
		}
		for name, action := range entry.Plugin.PermissionActions {
			if action == "" || !slices.ContainsFunc(routes, func(route web.Route) bool { return route.Name == name }) {
				r.Fail("invalid_permission_action", file, "Expected a registered route and nonempty action for "+name)
			}
		}
		if !check.Full {
			base := path.Join("plugins", entry.Manifest.ID)
			name := path.Join(base, "web/types/api.generated.ts")
			if _, err := fs.Stat(src.FS, name); errors.Is(err, fs.ErrNotExist) {
				checkMissingTypes(src, base, name, entry.Manifest.ID)
			}
		}
		counts.Components += pages.checkMenus(entry.Manifest.Menus, r)
		for _, setting := range entry.Manifest.Settings {
			counts.Components++
			pages.checkComponent(setting.Name, setting.Component, r)
		}
	}
	if check.Full && (len(contracts) > 0 || check.Plugin == "") {
		counts.Verification = check.runVerification(ctx, root, contracts, r)
	}
	r.Data = counts
}

func (check *Check) routeAccess(entry plugin.Entry, route web.Route, providers map[string][]string, file string, r *report.Report) {
	id := entry.Manifest.ID
	auth, guard := contract.AccessMiddlewareIndexes(check.Catalog, route)
	allowed := func(provider string) bool {
		_, required := entry.Manifest.Requires[provider]
		return provider == id || required
	}
	for _, name := range route.Middleware {
		ids := providers[name]
		if len(ids) > 0 && !slices.ContainsFunc(ids, allowed) {
			r.Fail("missing_dependency", file, route.Name+" uses "+name+". Add "+strings.Join(ids, " or ")+" to Requires or Dependencies.Plugins.")
		}
	}
	if guard < 0 {
		if entry.Plugin.PermissionActions[route.Name] != "" || check.Catalog.PermissionOwner(route.Name) != "" {
			r.Fail("missing_permission_middleware", file, route.Name+" has an action but no authorization middleware")
		}
		return
	}
	if auth < 0 || auth > guard {
		r.Fail("missing_authentication", file, route.Name+" requires authentication before authorization")
	}
	key := contract.PermissionFor(check.Catalog, entry, route)
	owner := check.Catalog.PermissionOwner(key)
	if owner == "" {
		r.Fail("missing_permission", file, route.Name+" uses undeclared permission "+key)
	} else if !allowed(owner) {
		r.Fail("missing_dependency", file, route.Name+" uses an action owned by "+owner+". Add it to Requires or Dependencies.Plugins.")
	}
}

func (pages componentFiles) checkMenus(menus []plugin.Menu, r *report.Report) int {
	count := 0
	for _, menu := range menus {
		if menu.Component != "" {
			count++
			pages.checkComponent(menu.Name, menu.Component, r)
		}
		count += pages.checkMenus(menu.Children, r)
	}
	return count
}

// ComponentLoader merges files by raw path before removing one trailing /index.
type componentFiles map[string]bool

func vuePages(src fs.FS) componentFiles {
	files := componentFiles{}
	add := func(dir, prefix string) {
		fs.WalkDir(src, dir, func(file string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() && strings.HasSuffix(file, ".vue") {
				files[prefix+strings.TrimSuffix(strings.TrimPrefix(file, dir), ".vue")] = true
			}
			return nil
		})
	}
	add("frontend/src/views", "")
	plugins, _ := fs.ReadDir(src, "plugins")
	for _, dir := range plugins {
		if dir.IsDir() {
			add(path.Join("plugins", dir.Name(), "web/pages"), "/plugins/"+dir.Name())
		}
	}
	return files
}

func (pages componentFiles) checkComponent(name, component string, r *report.Report) {
	direct := !strings.HasSuffix(component, "/index") && pages[component]
	index := pages[component+"/index"]
	if direct != index {
		return
	}
	base := path.Join("frontend/src/views", component)
	if pluginPath, ok := strings.CutPrefix(component, "/plugins/"); ok {
		id, page, _ := strings.Cut(pluginPath, "/")
		base = path.Join("plugins", id, "web/pages", page)
	}
	if direct {
		r.Fail("duplicate_component", base, name+" references duplicate Vue components: "+component)
	} else {
		r.Fail("missing_component", base, name+" references a missing Vue component: "+component)
	}
}
