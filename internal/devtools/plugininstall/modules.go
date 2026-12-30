package plugininstall

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"

	"go.catchadmin.com/catchadmin/internal/devtools/project"
	"go.catchadmin.com/catchadmin/internal/devtools/report"
)

// Copy only inputs to module resolution. Never run tidy in the user's tree.
func copyModuleSources(root, stage string) error {
	return filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == root {
			return nil
		}
		base := d.Name()
		if d.IsDir() {
			if strings.HasPrefix(base, ".") || base == "vendor" || base == "node_modules" || base == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(base, ".go") && base != "go.mod" && base != "go.sum" {
			return nil
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		dst := filepath.Join(stage, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0644)
	})
}

func readOptional(name string) ([]byte, error) {
	data, err := os.ReadFile(name)
	if os.IsNotExist(err) {
		return nil, nil
	}
	return data, err
}

// Keep local replacements usable inside the temporary project without
// publishing absolute paths. The host must see the staged plugins module.
func stageMod(root, stage, dir string, f *modfile.File, pins []*modfile.Require) error {
	// Reuse versions already selected by the host for imports that are new to
	// plugins. Tidy removes unused hints before we merge the candidate.
	have := make(map[string]bool)
	for _, req := range f.Require {
		have[req.Mod.Path] = true
	}
	for _, req := range pins {
		if req.Mod.Path != "plugins" && !have[req.Mod.Path] {
			f.AddNewRequire(req.Mod.Path, req.Mod.Version, true)
			have[req.Mod.Path] = true
		}
	}
	for _, rep := range f.Replace {
		if rep.New.Version != "" {
			continue
		}
		p := rep.New.Path
		if !filepath.IsAbs(p) {
			p = filepath.Join(root, dir, p)
		}
		if filepath.Clean(p) == filepath.Join(root, "plugins") {
			p = filepath.Join(stage, "plugins")
		}
		if err := f.AddReplace(rep.Old.Path, rep.Old.Version, p, ""); err != nil {
			return err
		}
	}
	data, err := f.Format()
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(stage, dir, "go.mod"), data, 0644)
}

func mergeRequirements(original, tidied []byte) ([]byte, []string, error) {
	old, err := modfile.Parse("go.mod", original, nil)
	if err != nil {
		return nil, nil, err
	}
	next, err := modfile.Parse("go.mod", tidied, nil)
	if err != nil {
		return nil, nil, err
	}
	if next.Go != nil && (old.Go == nil || next.Go.Version != old.Go.Version) {
		return nil, nil, fmt.Errorf("dependency resolution would change the Go version to %s", next.Go.Version)
	}
	have := map[string]*modfile.Require{}
	for _, req := range old.Require {
		have[req.Mod.Path] = req
	}
	all := slices.Clone(old.Require)
	var added []string
	changed := false
	for _, req := range next.Require {
		prev := have[req.Mod.Path]
		switch {
		case prev == nil:
			all = append(all, &modfile.Require{Mod: req.Mod, Indirect: req.Indirect})
			added = append(added, req.Mod.String())
			changed = true
		case prev.Mod.Version != req.Mod.Version:
			return nil, nil, fmt.Errorf("dependency conflict: %s would change from %s to %s", req.Mod.Path, prev.Mod.Version, req.Mod.Version)
		case prev.Indirect && !req.Indirect:
			prev.Indirect = false
			changed = true
		}
	}
	if !changed {
		return original, nil, nil
	}
	old.SetRequireSeparateIndirect(all)
	old.Cleanup()
	old.SortBlocks()
	data, err := old.Format()
	return data, added, err
}

func mergeChecksums(before, after []byte) []byte {
	lines := strings.FieldsFunc(string(before), func(c rune) bool { return c == '\n' })
	n := len(lines)
	seen := map[string]bool{}
	for _, line := range lines {
		seen[line] = true
	}
	for line := range strings.SplitSeq(string(after), "\n") {
		if line != "" && !seen[line] {
			lines = append(lines, line)
			seen[line] = true
		}
	}
	if len(lines) == n {
		return before
	}
	// Follow Go's module and semantic version order, including /go.mod hashes.
	var versions []module.Version
	records := make(map[module.Version][]string)
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := module.Version{Path: fields[0], Version: fields[1]}
		if _, ok := records[key]; !ok {
			versions = append(versions, key)
		}
		records[key] = append(records[key], line)
	}
	module.Sort(versions)
	var result bytes.Buffer
	for _, v := range versions {
		for _, line := range records[v] {
			fmt.Fprintln(&result, line)
		}
	}
	return result.Bytes()
}

var missingImport = regexp.MustCompile(`package plugins/([a-z][a-z0-9]*)(?:/[^ ]*)? is not in std`)

func (installer *Installer) pluginModules(ctx context.Context, root, stage string, r *report.Report, info *installInfo) error {
	src, err := os.ReadFile(filepath.Join(stage, "go.mod"))
	if err != nil {
		return err
	}
	host, err := modfile.Parse("go.mod", src, nil)
	if err != nil {
		return err
	}
	backend := info.Dependencies.Backend
	packages, err := project.BackendImports(stage, info.ID, backend)
	if err != nil {
		return err
	}
	if _, err := project.BackendRequirements(host, backend); err != nil {
		return fmt.Errorf("go.mod: %w", err)
	}
	pins := slices.Clone(host.Require)
	for _, name := range slices.Sorted(maps.Keys(backend)) {
		pins = append(pins, &modfile.Require{Mod: module.Version{Path: name, Version: backend[name]}})
	}
	for _, dir := range []string{"plugins", "."} {
		name := filepath.Join(stage, dir, "go.mod")
		before, mod := src, host
		if dir == "plugins" {
			before, err = os.ReadFile(name)
			if err != nil {
				return err
			}
			mod, err = modfile.Parse("plugins/go.mod", before, nil)
			if err != nil {
				return err
			}
			if _, err := project.BackendRequirements(mod, backend); err != nil {
				return fmt.Errorf("plugins/go.mod: %w", err)
			}
		}
		sums, err := readOptional(filepath.Join(stage, dir, "go.sum"))
		if err != nil {
			return err
		}
		if err := stageMod(root, stage, dir, mod, pins); err != nil {
			return err
		}
		tidy := exec.CommandContext(ctx, "go", "mod", "tidy", "-modfile=")
		tidy.Dir = filepath.Join(stage, dir)
		tidy.Env = append(slices.Clone(installer.Env), "GOWORK=off", "GOTOOLCHAIN=local", "GIT_TERMINAL_PROMPT=0", "PWD="+tidy.Dir)
		if _, err := tidy.Output(); err != nil {
			if exit, ok := err.(*exec.ExitError); ok {
				if id := missingImport.FindSubmatch(exit.Stderr); id != nil {
					return fmt.Errorf("plugin %s imports missing plugin %s", info.ID, id[1])
				}
			}
			return fmt.Errorf("go mod tidy failed for %s: %w. Check module availability and Go compatibility", dir, err)
		}
		tidied, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		merged, added, err := mergeRequirements(before, tidied)
		if err != nil {
			return fmt.Errorf("%s/go.mod: %w", dir, err)
		}
		pins = nil
		if !bytes.Equal(merged, before) {
			r.Update(filepath.Join(dir, "go.mod"), before, merged)
			info.Modules = append(info.Modules, added...)
		}
		candidate, err := modfile.Parse(name, merged, nil)
		if err != nil {
			return err
		}
		if err := stageMod(root, stage, dir, candidate, nil); err != nil {
			return err
		}
		after, err := readOptional(filepath.Join(stage, dir, "go.sum"))
		if err != nil {
			return err
		}
		if merged := mergeChecksums(sums, after); !bytes.Equal(sums, merged) {
			r.Update(filepath.Join(dir, "go.sum"), sums, merged)
		}
	}
	slices.Sort(info.Modules)
	info.Modules = slices.Compact(info.Modules)
	return project.CheckBackendModules(ctx, stage, backend, packages, installer.Env)
}

// The running host can select a different module through go.work. Only check
// linked dependencies here, since test-only imports need not be in the binary.
func checkLinkedModules(linked []*debug.Module, pins map[string]string) error {
	for _, dep := range linked {
		if want, pinned := pins[dep.Path]; pinned && (dep.Replace != nil || dep.Version != want) {
			return fmt.Errorf("host was not built with %s@%s as declared; check workspace replacements and rebuild", dep.Path, want)
		}
	}
	return nil
}
