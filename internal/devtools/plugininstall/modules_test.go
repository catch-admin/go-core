package plugininstall

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"go.catchadmin.com/catchadmin/internal/devtools/project"
	"go.catchadmin.com/catchadmin/internal/devtools/report"
)

// The only version available in the proxy's version list differs from the
// requested pseudo-version. Resolution must pin the latter before tidy runs.
func TestPluginBackendPinAndRetry(t *testing.T) {
	root, proxy := t.TempDir(), t.TempDir()
	const mod = "example.org/pinned"
	const version = "v0.0.0-20260601120000-123456abcdef"
	const prefix = mod + "/@v/"
	const file = "module " + mod + "\ngo 1.27\n"
	writeFixture(t, proxy, prefix+"list", []byte("v1.0.0\n"))
	writeFixture(t, proxy, prefix+version+".mod", []byte(file))
	writeFixture(t, proxy, prefix+version+".info", []byte(`{"Version":"`+version+`","Time":"2026-06-01T12:00:00Z"}`))
	writeFixture(t, proxy, prefix+version+".zip", testArchive(t, map[string]string{
		mod + "@" + version + "/go.mod":     file,
		mod + "@" + version + "/sub/lib.go": "package sub",
	}))
	cachedir, outside := t.TempDir(), t.TempDir()
	const sentinel = "module external\ngo 1.27\nrequire example.org/unused v0.0.1\n"
	writeFixture(t, outside, "external.mod", []byte(sentinel))
	flags := "GOFLAGS=-modcacherw -modfile=" + filepath.Join(outside, "external.mod")
	installer := &Installer{Env: append(os.Environ(), "GOPROXY=file://"+filepath.ToSlash(proxy), "GONOSUMDB="+mod, flags, "GOMODCACHE="+cachedir)}
	writeFixture(t, root, "go.mod", []byte("module app\ngo 1.27\nrequire plugins v0.0.0\nreplace plugins => ./plugins\n"))
	writeFixture(t, root, "main.go", []byte("package main\nimport _ \"plugins/news\""))
	writeFixture(t, root, "plugins/go.mod", []byte("module plugins\ngo 1.27\n"))
	writeFixture(t, root, "plugins/news/plugin.go", []byte("package news\nimport _ \"example.org/pinned/sub\""))
	info := &installInfo{ID: "news"}
	info.Dependencies.Backend = map[string]string{mod: version}
	stage := t.TempDir()
	if err := copyModuleSources(root, stage); err != nil {
		t.Fatal(err)
	}
	if err := installer.pluginModules(t.Context(), root, stage, &report.Report{}, info); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(outside, "external.mod")); err != nil || string(data) != sentinel {
		t.Fatalf("external module modified: %q %v", data, err)
	}
	if !slices.Equal(info.Modules, []string{mod + "@" + version}) {
		t.Fatalf("added modules: %v", info.Modules)
	}
	for _, name := range []string{"go.mod", "plugins/go.mod"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(stage, name)
			src, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(src), mod+" "+version) {
				t.Fatalf("pin missing: %s: %v", src, err)
			}
			writeFixture(t, stage, name, []byte(strings.ReplaceAll(string(src), version, "v1.0.0")))
			if err := project.CheckBackend(t.Context(), stage, info.ID, info.Dependencies.Backend, installer.Env); err == nil || !strings.Contains(err.Error(), "dependency conflict") {
				t.Fatalf("drift accepted: %v", err)
			}
			if err := installer.pluginModules(t.Context(), root, stage, &report.Report{}, info); err == nil || !strings.Contains(err.Error(), "dependency conflict") {
				t.Fatalf("install conflict: %v", err)
			}
			writeFixture(t, stage, name, src)
		})
	}

	t.Run("host runtime and test-only imports", func(t *testing.T) {
		src, err := os.ReadFile(filepath.Join(root, "go.mod"))
		if err != nil {
			t.Fatal(err)
		}
		writeFixture(t, stage, "go.mod", src)
		if err := project.CheckBackend(t.Context(), stage, info.ID, info.Dependencies.Backend, installer.Env); err == nil || !strings.Contains(err.Error(), "go.mod: missing") {
			t.Fatalf("missing runtime dependency: %v", err)
		}
		writeFixture(t, stage, "plugins/news/plugin.go", []byte("package news"))
		writeFixture(t, stage, "plugins/news/plugin_test.go", []byte("package news\nimport _ \"example.org/pinned/sub\""))
		if err := project.CheckBackend(t.Context(), stage, info.ID, info.Dependencies.Backend, installer.Env); err != nil {
			t.Fatalf("test-only import: %v", err)
		}
	})
}

func TestLinkedModuleDrift(t *testing.T) {
	pins := map[string]string{"example.org/pinned": "v1.0.0", "example.org/test": "v1.0.0"}
	dep := &debug.Module{Path: "example.org/pinned", Version: "v1.0.0"}
	linked := []*debug.Module{dep}
	if err := checkLinkedModules(linked, pins); err != nil {
		t.Fatal(err)
	}
	dep.Version = "v1.1.0"
	if err := checkLinkedModules(linked, pins); err == nil {
		t.Fatal("version drift was accepted")
	}
	dep.Version = "v1.0.0"
	dep.Replace = &debug.Module{Path: "../other"}
	if err := checkLinkedModules(linked, pins); err == nil {
		t.Fatal("workspace replacement was accepted")
	}
}
