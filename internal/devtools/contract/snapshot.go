package contract

import (
	"context"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"go.laravel.com/config"

	"go.catchadmin.com/catchadmin/internal/devtools/report"
	"go.catchadmin.com/catchadmin/plugin"
)

const (
	SnapshotCommand     = "catch:snapshot"
	CheckUpgradeCommand = "catch:check:upgrade"
)

type release struct {
	Format  int                      `json:"format"`
	Core    string                   `json:"core"`
	Plugins map[string]pluginRelease `json:"plugins"`
}

type pluginRelease struct {
	Version     string                  `json:"version"`
	Core        string                  `json:"core,omitempty"`
	Requires    map[string]string       `json:"requires"`
	Permissions []string                `json:"permissions"`
	Menus       map[string]string       `json:"menus"`
	Routes      map[string]routeRelease `json:"routes"`
	Migrations  map[string]string       `json:"migrations"`
}

type routeRelease struct {
	Methods    []string    `json:"methods"`
	URI        string      `json:"uri"`
	Domain     string      `json:"domain,omitempty"`
	Middleware []string    `json:"middleware"`
	Permission string      `json:"permission,omitempty"`
	Operations []Operation `json:"operations,omitempty"`
}

func (sel Selection) Snapshot(ctx context.Context, output string, r *report.Report) {
	current := sel.release(config.From(ctx).App.BasePath, r)
	if r.Failed() {
		return
	}
	if output == "" {
		r.Data = current
		return
	}
	data, err := report.PrettyJSON(current)
	if err != nil {
		r.Fail("encode_failed", output, err.Error())
		return
	}
	r.Add(output, append(data, '\n'))
}

func (sel Selection) release(root string, r *report.Report) release {
	out := release{Format: 1, Core: plugin.ContractVersion, Plugins: map[string]pluginRelease{}}
	for _, contract := range sel.Build(r) {
		entry := contract.Entry
		m := entry.Manifest
		slices.Sort(m.Permissions)
		p := pluginRelease{
			Version: m.Version, Core: m.Core, Requires: m.Requires, Permissions: m.Permissions,
			Routes: map[string]routeRelease{}, Menus: map[string]string{}, Migrations: map[string]string{},
		}
		addMenus(p.Menus, m.Menus, "/")
		for _, route := range contract.Routes {
			p.Routes[route.Name] = routeRelease{
				Methods: route.Methods, URI: route.URI, Domain: route.Domain, Middleware: route.Middleware,
				Permission: PermissionFor(sel.Catalog, entry, route), Operations: contract.Operations[route.Name],
			}
		}
		for _, migration := range entry.Plugin.Migrations {
			name := migration.Name
			file := "plugins/" + m.ID + "/database/migrations/" + name + ".go"
			p.Migrations[name] = ""
			if filepath.Base(name) != name {
				r.Warn("migration_unverified", m.ID, "Non-standard migration name: "+name)
				continue
			}
			data, err := os.ReadFile(filepath.Join(root, file))
			if err != nil {
				r.Warn("migration_unverified", file, "Cannot fingerprint migration source: "+err.Error())
				continue
			}
			p.Migrations[name] = fmt.Sprintf("%x", sha256.Sum256(data))
		}
		out.Plugins[m.ID] = p
	}
	return out
}

func addMenus(out map[string]string, menus []plugin.Menu, parent string) {
	for _, menu := range menus {
		full := menu.FullPath(parent)
		out[menu.Name] = full + " " + menu.Component
		addMenus(out, menu.Children, full)
	}
}

func (sel Selection) CheckUpgrade(ctx context.Context, from string, r *report.Report) {
	if from == "" {
		r.Fail("missing_snapshot", "", "Supply --from=<snapshot.json>")
		return
	}
	root := config.From(ctx).App.BasePath
	file := from
	if !filepath.IsAbs(file) {
		file = filepath.Join(root, file)
	}
	src, err := os.ReadFile(file)
	if err != nil {
		r.Fail("read_failed", from, err.Error())
		return
	}
	// Accept both --output files and stdout redirected from --json.
	var wrapper struct {
		Command string         `json:"command"`
		Data    jsontext.Value `json:"data"`
	}
	if json.Unmarshal(src, &wrapper) == nil && wrapper.Command == SnapshotCommand {
		src = wrapper.Data
	}
	var base release
	if err := json.Unmarshal(src, &base, json.RejectUnknownMembers(true)); err != nil || base.Format != 1 || base.Plugins == nil || base.Core == "" {
		r.Fail("invalid_snapshot", from, "Expected a complete version 1 snapshot. Run catch:snapshot on the baseline release.")
		return
	}
	selected := base.Plugins
	if sel.Plugin != "" {
		p, ok := base.Plugins[sel.Plugin]
		if !ok {
			r.Fail("missing_baseline", from, "No baseline for "+sel.Plugin)
			return
		}
		selected = map[string]pluginRelease{sel.Plugin: p}
	}
	current := sel.release(root, r)
	if r.Failed() {
		return
	}
	for id, old := range selected {
		now, ok := current.Plugins[id]
		if !ok {
			r.Fail("plugin_removed", id, "Previously registered plugin is missing")
			continue
		}
		comparePlugin(r, id, old, now, base)
	}
	r.Data = map[string]any{"from": from, "plugins": len(selected), "core": current.Core}
}
