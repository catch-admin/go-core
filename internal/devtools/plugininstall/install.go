// Package plugininstall stages, registers and activates GitHub plugins.
package plugininstall

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"

	"go.catchadmin.com/catchadmin/internal/builtin"
	"go.catchadmin.com/catchadmin/internal/devtools/generator"
	"go.catchadmin.com/catchadmin/internal/devtools/project"
	"go.catchadmin.com/catchadmin/internal/devtools/report"
	frontend "go.catchadmin.com/catchadmin/internal/installer"
	"go.catchadmin.com/catchadmin/internal/lifecycle"
)

const (
	pluginLock   = "plugins.lock"
	installChild = "CATCHADMIN_PLUGIN_INSTALL_STAGE="
)

// Installer uses the original process environment for child Go commands.
type Installer struct {
	State *lifecycle.Manager
	Env   []string
}

type installInfo struct {
	githubRelease
	ID         string   `json:"id"`
	Requires   []string `json:"requires"`
	Modules    []string `json:"added_modules"`
	Frontend   bool     `json:"frontend"`
	Migrations []string `json:"migrations_started"`
	Enabled    []string `json:"enabled"`
	Status     string   `json:"status"`
}

func Print(c *console.Console, machine bool, r *report.Report) error {
	info, ok := r.Data.(*installInfo)
	if machine || !ok {
		return r.Print(c, machine)
	}
	c.Linef("%s@%s (%s) → plugins/%s", info.Repository, info.Tag, info.Commit, info.ID)
	if len(info.Requires) > 0 {
		c.Line("插件依赖  " + strings.Join(info.Requires, ", "))
	}
	if len(info.Modules) != 0 {
		c.Line("Go 依赖变更  " + strings.Join(info.Modules, ", "))
	}
	if info.Frontend {
		c.Linef("前端依赖  plugins/%s/web/package.json", info.ID)
	}
	if len(info.Migrations) != 0 {
		c.Line("执行迁移  " + strings.Join(info.Migrations, ", "))
	}
	if len(info.Enabled) != 0 {
		c.Line("已启用  " + strings.Join(info.Enabled, " → "))
	}
	r.Data = nil
	if err := r.Print(c, false); err != nil {
		if info.Status == "incomplete" {
			c.Warn("已保留源码和安装进度。请核对失败步骤后用相同版本重试。")
		}
		return err
	}
	if r.DryRun {
		c.Info("预览完成。实际安装将加载插件，迁移并启用它和所需的依赖插件。")
	} else {
		c.Success("插件 " + info.ID + " 已安装并启用。请重载运行中的服务，含页面的插件需重新构建前端。")
	}
	return nil
}

func (installer *Installer) Install(ctx context.Context, source string, r *report.Report) {
	release, err := parsePluginSource(source)
	if err != nil {
		r.Fail("invalid_source", "", err.Error())
		return
	}
	root := config.From(ctx).App.BasePath
	for _, key := range installer.Env {
		if stage, ok := strings.CutPrefix(key, installChild); ok {
			if !filepath.IsAbs(stage) || r.DryRun {
				r.Fail("stage_failed", "", "Invalid installation stage")
				return
			}
			// Host and plugin startup logs may share stdout with the CLI.
			out, err := os.OpenFile(filepath.Join(stage, "result.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				r.Fail("stage_failed", "", err.Error())
				return
			}
			installer.finishPlugin(ctx, root, stage, release, r)
			err = json.MarshalWrite(out, r)
			if closeErr := out.Close(); err != nil || closeErr != nil {
				r.Fail("stage_failed", "", "Cannot write installation result")
			}
			return
		}
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	installer.fetchPlugin(ctx, root, client, release, r)
}

func readPluginLock(root string) (map[string]githubRelease, []byte, error) {
	data, err := readOptional(filepath.Join(root, pluginLock))
	if err != nil {
		return nil, nil, err
	}
	lock := map[string]githubRelease{}
	if data != nil {
		if err := json.Unmarshal(data, &lock, json.RejectUnknownMembers(true)); err != nil || lock == nil {
			return nil, nil, fmt.Errorf("invalid plugins.lock")
		}
		for id, p := range lock {
			if !project.ValidPluginID(id) || p.Repository == "" || p.Tag == "" || !commitID.MatchString(p.Commit) || len(p.Digest) != 64 {
				return nil, nil, fmt.Errorf("invalid plugins.lock entry for %q", id)
			}
		}
	}
	return lock, data, nil
}

func (info *installInfo) readPackage(dir string) error {
	for _, name := range []string{"plugin.go", "operations.go"} {
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("expected a valid %s in the repository root", name)
		}
		if !project.ValidPluginID(file.Name.Name) || info.ID != "" && info.ID != file.Name.Name {
			return fmt.Errorf("invalid or inconsistent plugin package in %s", name)
		}
		info.ID = file.Name.Name
		if name == "plugin.go" {
			info.Requires = literalDependencies(file)
		}
	}
	return info.readFrontend(dir)
}

func (info *installInfo) readFrontend(dir string) error {
	file, err := os.Stat(filepath.Join(dir, "web", "package.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !file.Mode().IsRegular() {
		return fmt.Errorf("expected a regular web/package.json")
	}
	info.Frontend = true
	return nil
}

// Preview never executes Entry. Only the loaded Catalog can resolve dynamic declarations.
func literalDependencies(file *ast.File) []string {
	imports := project.Imports(file)
	var ids []string
	for lit := range ast.Preorder(file) {
		m, ok := lit.(*ast.CompositeLit)
		if !ok {
			continue
		}
		sel, ok := m.Type.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Manifest" || project.SelectorPackage(sel.X, imports) != project.CoreModule+"/plugin" {
			continue
		}
		deps, ok := project.LiteralField(m, "Requires").(*ast.CompositeLit)
		if !ok {
			continue
		}
		for _, elt := range deps.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				if id := project.LiteralString(kv.Key); project.ValidPluginID(id) {
					ids = append(ids, id)
				}
			}
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (installer *Installer) fetchPlugin(ctx context.Context, root string, client *http.Client, p githubRelease, r *report.Report) {
	if err := p.resolve(ctx, client); err != nil {
		r.Fail("version_unavailable", "", err.Error())
		return
	}
	stage, err := os.MkdirTemp("", "catch-plugin-*")
	if err != nil {
		r.Fail("stage_failed", "", err.Error())
		return
	}
	defer os.RemoveAll(stage)
	src := filepath.Join(stage, "source")
	if err := os.Mkdir(src, 0700); err != nil {
		r.Fail("stage_failed", "", err.Error())
		return
	}
	if err := p.download(ctx, client, src); err != nil {
		r.Fail("download_failed", "", err.Error())
		return
	}
	info := &installInfo{githubRelease: p, Status: "planned"}
	if err := info.readPackage(src); err != nil {
		r.Fail("invalid_plugin", "", err.Error())
		return
	}
	id := info.ID
	r.Data = info
	dir := "plugins/" + id
	target := filepath.Join(root, dir)
	if fi, err := os.Lstat(filepath.Join(root, "plugins")); err != nil || !fi.IsDir() {
		r.Fail("invalid_host", "plugins", "Expected a local plugins directory")
		return
	}
	if !r.DryRun {
		guard := filepath.Join(root, ".catch-plugin-install")
		if err := os.Mkdir(guard, 0700); err != nil {
			r.Fail("install_busy", "", "Cannot acquire .catch-plugin-install. Check for an active installation.")
			return
		}
		defer os.Remove(guard)
	}
	lock, before, err := readPluginLock(root)
	if err != nil {
		r.Fail("invalid_lock", pluginLock, err.Error())
		return
	}
	for other, rec := range lock {
		if rec.Repository == p.Repository && other != id {
			r.Fail("source_conflict", pluginLock, "Repository already installed as "+other)
			return
		}
	}
	catalog := installer.State.Catalog()
	if old, ok := lock[id]; ok {
		if old != p {
			r.Fail("source_conflict", pluginLock, "Already locked to "+old.Repository+"@"+old.Tag+" ("+old.Commit+")")
			return
		}
		// Only retries may ignore installed dependencies. Rollback checks the entire tree.
		digest, err := digestTree(target, filepath.Join(target, "web", "node_modules"))
		if err != nil || digest != p.Digest || !catalog.Has(id) {
			r.Fail("local_changes", dir, "Local source or registration differs from the locked plugin")
			return
		}
		r.Files = append(r.Files, report.Change{Path: dir, Action: "unchanged"})
		if !r.DryRun && installer.validRelease(info, r) {
			installer.activatePlugin(ctx, root, info, r)
		}
		return
	}
	if catalog.Has(id) {
		r.Fail("plugin_id_taken", dir, "Plugin ID already registered: "+id)
		return
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		r.Fail("file_conflict", dir, "Plugin directory is occupied or inaccessible")
		return
	}
	if r.DryRun {
		for _, dep := range info.Requires {
			if !catalog.Has(dep) {
				r.Warn("missing_dependency", dir+"/plugin.go", "Plugin not registered: "+dep)
			}
		}
	}

	installer.stagePlugin(ctx, root, stage, src, lock, before, info, r)
}

func (installer *Installer) stagePlugin(ctx context.Context, root, stage, src string, lock map[string]githubRelease, before []byte, info *installInfo, r *report.Report) {
	id := info.ID
	dir := "plugins/" + id
	stagingDir := filepath.Join(stage, "app")
	if err := copyModuleSources(root, stagingDir); err != nil {
		r.Fail("stage_failed", "", err.Error())
		return
	}
	stageTarget := filepath.Join(stagingDir, dir)
	if err := os.Rename(src, stageTarget); err != nil {
		r.Fail("stage_failed", dir, err.Error())
		return
	}
	entry := filepath.Join(stagingDir, generator.PluginListPath)
	original, err := os.ReadFile(entry)
	if err != nil {
		r.Fail("invalid_host", generator.PluginListPath, "Expected a standard plugins.All() registry")
		return
	}
	next, err := generator.RegisterPlugin(original, id)
	if err != nil {
		r.Fail("registration_conflict", generator.PluginListPath, err.Error())
		return
	}
	if err := os.WriteFile(entry, next, 0644); err != nil {
		r.Fail("stage_failed", generator.PluginListPath, err.Error())
		return
	}

	r.Files = append(r.Files, report.Change{Path: dir, Action: "create"})
	if err := installer.pluginModules(ctx, root, stagingDir, r, info); err != nil {
		r.Fail("module_resolution_failed", dir, err.Error())
		return
	}
	lock[id] = info.githubRelease
	data, err := report.PrettyJSON(lock)
	if err != nil {
		r.Fail("invalid_lock", pluginLock, err.Error())
		return
	}
	r.Update(pluginLock, before, append(data, '\n'))
	r.Update(generator.PluginListPath, original, next)
	for i := 1; i < len(r.Files); i++ {
		r.Files[i].PlanWrite()
	}
	if r.DryRun || r.Failed() {
		return
	}
	if err := writePlugin(root, stageTarget, r.Files); err != nil {
		r.Fail("write_failed", dir, err.Error())
		rollbackPlugin(root, info, r)
		return
	}
	installer.reloadPlugin(ctx, root, stage, info, r)
}

func writePlugin(root, src string, files []report.Change) error {
	host, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer host.Close()
	dir := files[0].Path
	if err := host.Mkdir(dir, 0755); err != nil {
		return err
	}
	files[0].Action = "created"
	if err := os.CopyFS(filepath.Join(root, dir), os.DirFS(src)); err != nil {
		return err
	}
	for i := 1; i < len(files); i++ {
		f := &files[i]
		if err := f.WriteIfUnchanged(host); err != nil {
			return err
		}
		f.Action += "d"
	}
	return nil
}

// Undo only bytes written by this installation. Never overwrite competing edits.
func rollbackPlugin(root string, info *installInfo, r *report.Report) {
	host, err := os.OpenRoot(root)
	if err != nil {
		r.Fail("rollback_failed", "", err.Error())
		return
	}
	defer host.Close()
	for i := len(r.Files) - 1; i >= 0; i-- {
		f := &r.Files[i]
		if f.Action != "created" && f.Action != "updated" {
			continue
		}
		if i == 0 {
			hash, err := pluginDigest(filepath.Join(root, f.Path))
			if err != nil || hash != info.Digest || host.RemoveAll(f.Path) != nil {
				r.Fail("rollback_failed", f.Path, "Review the partially installed directory")
				return
			}
		} else if err := f.Restore(host); err != nil {
			r.Fail("rollback_failed", f.Path, err.Error())
			return
		}
		f.Action = "restored"
	}
	info.Status = "restored"
}

// A fresh process is required to see the new Go import. The marker separates
// reversible source changes from dependency installation and migrations.
func (installer *Installer) reloadPlugin(ctx context.Context, root, stage string, info *installInfo, r *report.Report) {
	child := exec.CommandContext(ctx, "go", "run", "-mod=readonly", ".", builtin.InstallPluginCommand, info.Repository+"@"+info.Tag, "--json")
	child.Dir = root
	child.Env = append(slices.Clone(installer.Env), installChild+stage, "PWD="+root, "NO_COLOR=1")
	var stderr bytes.Buffer
	child.Stderr = &stderr
	err := child.Run()
	out, readErr := os.ReadFile(filepath.Join(stage, "result.json"))
	var result struct {
		Data   installInfo    `json:"data"`
		Issues []report.Issue `json:"issues"`
	}
	if readErr == nil && json.Unmarshal(out, &result) == nil && result.Data.ID == info.ID {
		info.Migrations, info.Enabled, info.Status = result.Data.Migrations, result.Data.Enabled, result.Data.Status
		info.Requires = result.Data.Requires
		r.Issues = append(r.Issues, result.Issues...)
		if err == nil && info.Status == "installed" {
			return
		}
	}
	if !r.Failed() {
		msg := "Unable to load the registered plugin. Check the package, manifest and dependencies."
		if id := missingImport.FindSubmatch(stderr.Bytes()); id != nil {
			msg = fmt.Sprintf("Plugin %s imports missing plugin %s", info.ID, id[1])
		}
		for line := range strings.SplitSeq(stderr.String(), "\n") {
			if strings.Contains(line, "requires missing plugin") || strings.Contains(line, "requires core") || strings.Contains(line, "dependency cycle") || strings.Contains(line, "does not satisfy") || strings.Contains(line, "duplicate plugin ID") {
				msg = strings.TrimSpace(line)
				break
			}
		}
		r.Fail("plugin_load_failed", generator.PluginListPath, msg)
	}
	if _, err := os.Stat(filepath.Join(stage, "migrating")); os.IsNotExist(err) {
		rollbackPlugin(root, info, r)
	} else {
		info.Status = "incomplete"
	}
}

func (installer *Installer) finishPlugin(ctx context.Context, root, stage string, p githubRelease, r *report.Report) {
	lock, _, err := readPluginLock(root)
	if err != nil {
		r.Fail("invalid_lock", pluginLock, err.Error())
		return
	}
	for id, rec := range lock {
		if rec.Repository != p.Repository || rec.Tag != p.Tag {
			continue
		}
		info := &installInfo{githubRelease: rec, ID: id}
		r.Data = info
		if !installer.validRelease(info, r) {
			return
		}
		if err := info.readFrontend(filepath.Join(root, "plugins", id)); err != nil {
			r.Fail("invalid_plugin", "plugins/"+id+"/web/package.json", err.Error())
			return
		}
		if os.Mkdir(filepath.Join(stage, "migrating"), 0700) != nil {
			r.Fail("stage_failed", "", "Invalid installation stage")
			return
		}
		installer.activatePlugin(ctx, root, info, r)
		return
	}
	r.Fail("invalid_lock", pluginLock, "Missing installation record")
}

func (installer *Installer) validRelease(info *installInfo, r *report.Report) bool {
	entry, ok := installer.State.Catalog().Lookup(info.ID)
	if !ok || strings.TrimPrefix(entry.Manifest.Version, "v") != strings.TrimPrefix(info.Tag, "v") {
		r.Fail("manifest_mismatch", "plugins/"+info.ID+"/plugin.go", "Manifest ID must match the package and version must match the Git tag")
		return false
	}
	return true
}

func (installer *Installer) activatePlugin(ctx context.Context, root string, info *installInfo, r *report.Report) {
	info.Requires = installer.State.Catalog().Dependencies(info.ID)
	if info.Frontend {
		if err := frontend.InstallPluginFrontend(ctx, root, info.ID, installer.Env); err != nil {
			info.Status = "incomplete"
			r.Fail("frontend_install_failed", "plugins/"+info.ID+"/web/package.json", err.Error())
			return
		}
	}
	var err error
	info.Migrations, info.Enabled, err = installer.State.InstallPlugin(ctx, info.ID)
	if err != nil {
		info.Status = "incomplete"
		laravel.Report(ctx, err)
		r.Fail("initialization_failed", "plugins/"+info.ID, err.Error())
		return
	}
	info.Status = "installed"
}
