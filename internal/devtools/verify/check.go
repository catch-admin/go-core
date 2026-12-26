// Package verify checks a host project against its registered plugins and API contracts.
package verify

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/web"

	"go.catchadmin.com/catchadmin/internal/devtools/contract"
	"go.catchadmin.com/catchadmin/internal/devtools/inspect"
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
		counts.Components += checkMenus(root, entry.Manifest.Menus, r)
		for _, setting := range entry.Manifest.Settings {
			counts.Components++
			checkComponent(root, setting.Name, setting.Component, r)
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
			r.Fail("missing_dependency", file, route.Name+" uses "+name+". Add "+strings.Join(ids, " or ")+" to Requires.")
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
		r.Fail("missing_dependency", file, route.Name+" uses an action owned by "+owner+". Add it to Requires.")
	}
}

func checkMenus(root string, menus []plugin.Menu, r *report.Report) int {
	count := 0
	for _, menu := range menus {
		if menu.Component != "" {
			count++
			checkComponent(root, menu.Name, menu.Component, r)
		}
		count += checkMenus(root, menu.Children, r)
	}
	return count
}

// Keep resolution in step with frontend/src/router/core/ComponentLoader.ts.
func checkComponent(root, name, component string, r *report.Report) {
	bases := []string{path.Join("frontend/src/views", component), path.Join("web/src/views", component), path.Join("src/views", component)}
	if pluginPath, ok := strings.CutPrefix(component, "/plugins/"); ok {
		id, page, _ := strings.Cut(pluginPath, "/")
		bases = []string{path.Join("plugins", id, "web/pages", page)}
	}
	for _, base := range bases {
		for _, file := range []string{base + ".vue", base + "/index.vue"} {
			if info, err := os.Stat(filepath.Join(root, file)); err == nil && info.Mode().IsRegular() {
				return
			}
		}
	}
	r.Fail("missing_component", bases[0], name+" references a missing Vue component: "+component)
}
