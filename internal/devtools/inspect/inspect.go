// Package inspect locates plugin routes, handlers, models and frontend references in a host project.
package inspect

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"go.laravel.com/config"

	"go.catchadmin.com/catchadmin/internal/devtools/contract"
	"go.catchadmin.com/catchadmin/internal/devtools/project"
	"go.catchadmin.com/catchadmin/internal/devtools/report"
	"go.catchadmin.com/catchadmin/plugin"
)

type Query struct {
	contract.Selection
	Model, Table, Component, API string
	Related                      bool
}

type pluginInfo struct {
	plugin.Manifest
	FrontendDependencies map[string]string `json:"frontend_dependencies,omitempty"`
	Entry                string            `json:"entry,omitempty"`
	Routes               []routeInfo       `json:"routes"`
}

type operationInfo struct {
	contract.Operation
	Name    string `json:"name"`
	Summary string `json:"summary,omitempty"`
}

type routeInfo struct {
	Name            string          `json:"name"`
	Methods         []string        `json:"methods"`
	URI             string          `json:"uri"`
	Domain          string          `json:"domain,omitempty"`
	Handler         string          `json:"handler"`
	Source          handlerSource   `json:"source,omitzero"`
	Middleware      []string        `json:"middleware"`
	Authenticated   bool            `json:"authenticated"`
	Permission      string          `json:"permission,omitempty"`
	PermissionOwner string          `json:"permission_owner,omitempty"`
	Operations      []operationInfo `json:"operations,omitempty"`
	Related         *relatedInfo    `json:"related,omitempty"`
}

func (q *Query) Run(ctx context.Context, r *report.Report) {
	root := config.From(ctx).App.BasePath
	if !q.Related && q.Model == "" && q.Table == "" && q.Component == "" && q.API == "" {
		q.inspectRoutes(root, r, nil)
		return
	}
	count := 0
	for _, filter := range []string{q.Route, q.Model, q.Table, q.Component, q.API} {
		if filter != "" {
			count++
		}
	}
	if count != 1 || q.Related && q.Route == "" {
		r.Fail("invalid_filter", "", "Select one of --route, --model, --table, --component or --api. --related requires --route.")
		return
	}
	if q.Table != "" && !project.ValidColumn(q.Table) {
		r.Fail("invalid_table", "", "Use an unqualified snake_case table name.")
		return
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		r.Fail("source_unavailable", "", "Cannot open the host project.")
		return
	}
	defer dir.Close()
	src := &Source{FS: dir.FS(), Report: r}
	if q.Related {
		q.inspectRoutes(root, r, src)
		return
	}
	entries := q.Entries(r)
	if r.Failed() {
		return
	}
	if q.API != "" {
		src.inspectAPI(ctx, root, q.API, sourceRoots(entries, q.Plugin == ""))
	} else if q.Component != "" {
		src.inspectComponent(q, entries)
	} else {
		src.inspectModels(ctx, q, entries)
	}
}

func (q *Query) inspectRoutes(root string, r *report.Report, src *Source) {
	index := make(HandlerIndex)
	var plugins []pluginInfo
	for _, item := range q.Build(r) {
		entry := item.Entry
		info := pluginInfo{Manifest: entry.Manifest, Entry: EntryFile(root, entry.Manifest.ID)}
		if dir, err := os.OpenRoot(filepath.Join(root, "plugins", entry.Manifest.ID)); err == nil {
			frontend, _, err := project.PluginFrontend(dir.FS())
			dir.Close()
			if err != nil {
				r.Warn("invalid_frontend", "plugins/"+entry.Manifest.ID+"/web/package.json", err.Error())
			}
			info.FrontendDependencies = frontend
		}
		for _, route := range item.Routes {
			key := contract.PermissionFor(q.Catalog, entry, route)
			detail := routeInfo{
				Name: route.Name, Methods: route.Methods, URI: route.URI, Domain: route.Domain,
				Handler: route.Handler, Source: index.Handler(root, route.Handler),
				Middleware: route.Middleware, Authenticated: contract.Authenticated(q.Catalog, route),
				Permission: key, PermissionOwner: q.Catalog.PermissionOwner(key),
			}
			for _, op := range item.Operations[route.Name] {
				detail.Operations = append(detail.Operations, operationInfo{
					Operation: op, Name: op.Name, Summary: op.Summary,
				})
			}
			if src != nil {
				detail.Related = src.related(q, detail)
			}
			info.Routes = append(info.Routes, detail)
			if q.Route != "" {
				info.Menus = menusFor(info.Menus, key)
				maps.DeleteFunc(info.PermissionMenus, func(k, _ string) bool { return k != key })
				info.Settings, info.Permissions, info.PermissionTitles = nil, nil, nil
			}
		}
		if q.Route == "" || len(info.Routes) > 0 {
			plugins = append(plugins, info)
		}
	}
	if q.Route != "" && len(plugins) == 0 && !r.Failed() {
		r.Fail("unknown_route", "", "No matching plugin route: "+q.Route)
	}
	r.Data = struct {
		Plugins []pluginInfo `json:"plugins"`
	}{plugins}
}

func menusFor(menus []plugin.Menu, permission string) []plugin.Menu {
	var matches []plugin.Menu
	for _, menu := range menus {
		menu.Children = menusFor(menu.Children, permission)
		menu.Actions = slices.DeleteFunc(menu.Actions, func(a plugin.MenuAction) bool { return a.Permission != permission })
		if len(menu.Actions) > 0 || len(menu.Children) > 0 {
			matches = append(matches, menu)
		}
	}
	return matches
}
