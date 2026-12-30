package project

import (
	"context"
	"fmt"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

// Like tidy, include files for every target and tag except ignore. A negated
// target tag can match too, including in expressions such as !linux && cgo.
func matchesTidy(expr constraint.Expr, positive bool) bool {
	switch x := expr.(type) {
	case *constraint.TagExpr:
		return x.Tag != "ignore" && positive
	case *constraint.NotExpr:
		return !matchesTidy(x.X, !positive)
	case *constraint.AndExpr:
		return matchesTidy(x.X, positive) && matchesTidy(x.Y, positive)
	case *constraint.OrExpr:
		return matchesTidy(x.X, positive) || matchesTidy(x.Y, positive)
	}
	return false
}

// BackendImports checks direct imports before tidy can choose unpinned versions.
// Prefix matches are provisional until Go resolves the actual module owners.
func BackendImports(root, id string, backend map[string]string) ([]string, error) {
	if len(backend) == 0 {
		return nil, nil
	}
	files := os.DirFS(filepath.Join(root, "plugins", id))
	packages := map[string]bool{}
	used := map[string]bool{}
	err := fs.WalkDir(files, ".", func(file string, d fs.DirEntry, err error) error {
		if err != nil || file == "." {
			return err
		}
		name := d.Name()
		hidden := strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
		if d.IsDir() {
			if hidden || name == "node_modules" || name == "vendor" || name == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if hidden || !strings.HasSuffix(name, ".go") || !d.Type().IsRegular() {
			return nil
		}
		src, err := fs.ReadFile(files, file)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, src, parser.ImportsOnly|parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, group := range f.Comments {
			if group.Pos() > f.Package {
				break
			}
			for _, comment := range group.List {
				if expr, err := constraint.Parse(comment.Text); err == nil && !matchesTidy(expr, true) {
					return nil
				}
			}
		}
		for _, spec := range f.Imports {
			pkg, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			prefix, _, _ := strings.Cut(pkg, "/")
			if !strings.Contains(prefix, ".") || prefix == "go.laravel.com" || pkg == CoreModule || strings.HasPrefix(pkg, CoreModule+"/") {
				continue
			}
			if err := module.CheckImportPath(pkg); err != nil {
				return err
			}
			found := false
			for mod := range backend {
				if pkg == mod || strings.HasPrefix(pkg, mod+"/") {
					used[mod] = true
					found = true
				}
			}
			if !found {
				return fmt.Errorf("%s imports %s without a module in Manifest.Dependencies.Backend", file, pkg)
			}
			packages[pkg] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(packages)), checkUsed(backend, used)
}

func checkUsed(backend map[string]string, used map[string]bool) error {
	for _, mod := range slices.Sorted(maps.Keys(backend)) {
		if !used[mod] {
			return fmt.Errorf("unused module in Manifest.Dependencies.Backend: %s", mod)
		}
	}
	return nil
}

// BackendRequirements rejects version drift before resolution, including a
// replace directive that would substitute other code for the requested version.
func BackendRequirements(f *modfile.File, backend map[string]string) ([]string, error) {
	var found []string
	if len(backend) == 0 {
		return nil, nil
	}
	for _, excluded := range f.Exclude {
		if backend[excluded.Mod.Path] == excluded.Mod.Version {
			return nil, fmt.Errorf("dependency conflict: %s is excluded", excluded.Mod.String())
		}
	}
	for _, rep := range f.Replace {
		if version, ok := backend[rep.Old.Path]; ok && (rep.Old.Version == "" || rep.Old.Version == version) {
			return nil, fmt.Errorf("dependency conflict: %s@%s is replaced", rep.Old.Path, version)
		}
	}
	for _, req := range f.Require {
		if version, ok := backend[req.Mod.Path]; ok {
			if req.Mod.Version != version {
				return nil, fmt.Errorf("dependency conflict: %s requires %s, found %s", req.Mod.Path, version, req.Mod.Version)
			}
			found = append(found, req.Mod.Path)
		}
	}
	return found, nil
}

// CheckBackend checks the two standalone modules using only local inputs. The
// application need not require packages used only by the plugin's tests.
func CheckBackend(ctx context.Context, root, id string, backend map[string]string, env []string) error {
	packages, err := BackendImports(root, id, backend)
	if err != nil {
		return err
	}
	return CheckBackendModules(ctx, root, backend, packages, env)
}

// CheckBackendModules validates the module owners of the imports collected before tidy.
func CheckBackendModules(ctx context.Context, root string, backend map[string]string, packages, env []string) error {
	if len(backend) == 0 {
		return nil
	}
	owners := map[string]string{}
	for _, dir := range []string{"plugins", "."} {
		base := filepath.Join(root, dir)
		name := filepath.Join(dir, "go.mod")
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			return err
		}
		f, err := modfile.Parse(name, data, nil)
		if err != nil {
			return err
		}
		names, err := BackendRequirements(f, backend)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if dir == "plugins" {
			for _, mod := range slices.Sorted(maps.Keys(backend)) {
				if !slices.Contains(names, mod) {
					return fmt.Errorf("plugins/go.mod: missing %s@%s", mod, backend[mod])
				}
			}
		} else if len(names) < len(backend) {
			// Match the application's reachable packages, excluding tests as
			// well as helper packages imported only by tests.
			out, err := goList(ctx, base, env, "-deps", "-f", "{{.ImportPath}}", "./...")
			if err != nil {
				return fmt.Errorf("go.mod: missing or stale backend requirements: %w", err)
			}
			for pkg := range strings.Lines(string(out)) {
				if mod, ok := owners[strings.TrimSpace(pkg)]; ok && !slices.Contains(names, mod) {
					return fmt.Errorf("go.mod: missing %s@%s", mod, backend[mod])
				}
			}
			packages = slices.DeleteFunc(packages, func(pkg string) bool { return !slices.Contains(names, owners[pkg]) })
		}
		if len(packages) == 0 {
			continue
		}
		used, err := checkOwners(ctx, base, env, packages, backend, owners)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if dir == "plugins" {
			if err := checkUsed(backend, used); err != nil {
				return err
			}
		}
	}
	return nil
}

// Explicitly override GOFLAGS=-modfile so the module being checked is
// always the one in base, as it is during staging.
func goList(ctx context.Context, base string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "go", append([]string{"list", "-modfile=", "-mod=readonly", "-e"}, args...)...)
	cmd.Dir = base
	cmd.Env = append(slices.Clone(env), "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GONOPROXY=none", "PWD="+base)
	return cmd.Output()
}

// -e retains module ownership for packages that cannot be built on this
// platform and for cached modules without release metadata.
func checkOwners(ctx context.Context, base string, env, packages []string, backend, owners map[string]string) (map[string]bool, error) {
	args := []string{"-find", "-f", "{{.ImportPath}} {{if .Module}}{{.Module.Path}} {{.Module.Version}}{{if .Module.Replace}} replaced{{end}}{{end}}"}
	out, err := goList(ctx, base, env, append(args, packages...)...)
	if err != nil {
		return nil, fmt.Errorf("cannot verify Manifest.Dependencies.Backend: %w", err)
	}
	used := map[string]bool{}
	for line := range strings.Lines(string(out)) {
		pkg, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		mod, version, _ := strings.Cut(rest, " ")
		if mod == "" {
			return nil, fmt.Errorf("cannot resolve the Go module providing %s", pkg)
		}
		if want, ok := backend[mod]; !ok || version != want {
			return nil, fmt.Errorf("%s resolves to %s@%s, declare the matching module version in Manifest.Dependencies.Backend", pkg, mod, version)
		}
		if owner, ok := owners[pkg]; ok && owner != mod {
			return nil, fmt.Errorf("%s resolves to %s instead of %s", pkg, mod, owner)
		}
		owners[pkg] = mod
		used[mod] = true
	}
	return used, nil
}
