// Package generator scaffolds plugins and CRUD resources in a host project.
package generator

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"

	"go.laravel.com/config"

	"go.catchadmin.com/catchadmin/internal/devtools/project"
	"go.catchadmin.com/catchadmin/internal/devtools/report"
	"go.catchadmin.com/catchadmin/plugin"
)

func PluginIDHint(r *report.Report, id string) {
	entry := "plugins/" + id + "/plugin.go"
	for _, file := range r.Files {
		if file.Path == entry && (file.Action == "create" || file.Action == "created") {
			r.Warn("plugin_id_hint", entry, fmt.Sprintf(
				"Plugin ID %q also names the directory and Go package. For public plugins, consider an author or brand prefix (e.g. jack%s) to avoid naming conflicts.", id, id))
			return
		}
	}
}

func Plugin(ctx context.Context, catalog *plugin.Catalog, id, title string, register bool, r *report.Report) {
	if id == "core" {
		r.Fail("invalid_id", "", "The core locale namespace is reserved. Choose a different plugin ID.")
		return
	}
	if !project.ValidPluginID(id) {
		r.Fail("invalid_id", "", "Choose a Go package name starting with a lowercase letter, followed by lowercase letters or digits")
		return
	}
	root := config.From(ctx).App.BasePath
	dir := "plugins/" + id + "/"
	if _, err := os.Stat(filepath.Join(root, dir, "plugin.go")); catalog.Has(id) && os.IsNotExist(err) {
		r.Fail("plugin_id_taken", dir+"plugin.go", "The host already provides a plugin with ID "+id)
		return
	}
	spec := struct{ ID, Title, Core string }{id, cmp.Or(title, id), "^" + plugin.ContractVersion}
	render(r, "plugin", dir, spec, []target{
		{"entry", "plugin.go"},
		{"operations", "operations.go"},
		{"errors", id + "err/errors.go"},
		{"zh-CN", "lang/zh-CN.json"},
		{"en", "lang/en.json"},
		{"test", "tests/plugin_test.go"},
		{"readme", "README.md"},
	})
	if register {
		src, err := os.ReadFile(filepath.Join(root, PluginListPath))
		if err != nil {
			r.Fail("read_failed", PluginListPath, err.Error())
			return
		}
		out, err := RegisterPlugin(src, id)
		if err != nil {
			r.Fail("registration_conflict", PluginListPath, err.Error())
			return
		}
		r.Update(PluginListPath, src, out)
	}
}
