package project

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
)

func TestBackendImports(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "plugins", "news")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"plugin.go": `package news
import ("fmt"; "go.laravel.com/db"; "go.catchadmin.com/catchadmin/plugin"; "plugins/admin"; "example.org/core/lib")`,
		"tool.go":        "//go:build ignore && windows\n\npackage main\nimport _ \"example.org/ignored\"",
		"conditional.go": "//go:build !linux && cgo\n\npackage news\nimport _ \"example.org/tagged/sub\"",
		"plugin_test.go": "package news\nimport _ \"example.org/test\"",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	backend := map[string]string{"example.org/core": "v1.0.0", "example.org/tagged": "v1.0.0", "example.org/test": "v1.0.0"}
	got, err := BackendImports(root, "news", backend)
	if err != nil || !slices.Equal(got, []string{"example.org/core/lib", "example.org/tagged/sub", "example.org/test"}) {
		t.Fatalf("imports: %v %v", got, err)
	}
	backend["example.org/unused"] = "v1.0.0"
	if _, err := BackendImports(root, "news", backend); err == nil || !strings.Contains(err.Error(), "unused module") {
		t.Fatalf("unused module: %v", err)
	}
	delete(backend, "example.org/test")
	if _, err := BackendImports(root, "news", backend); err == nil || !strings.Contains(err.Error(), "plugin_test.go imports example.org/test") {
		t.Fatalf("test import: %v", err)
	}
}

func TestBackendNestedModuleOwner(t *testing.T) {
	// Reuse Core's local graph. otel/trace belongs to its own module.
	root := t.TempDir()
	dir := filepath.Join(root, "plugins/news")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.go"), []byte("package news\nimport _ \"go.opentelemetry.io/otel/trace\""), 0644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(filepath.Join("../../..", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "plugins", name), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(filepath.Join(root, "plugins/go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		t.Fatal(err)
	}
	versions := map[string]string{}
	for _, req := range f.Require {
		versions[req.Mod.Path] = req.Mod.Version
	}
	backend := map[string]string{"go.opentelemetry.io/otel": versions["go.opentelemetry.io/otel"]}
	if err := CheckBackend(t.Context(), root, "news", backend, os.Environ()); err == nil || !strings.Contains(err.Error(), "resolves to go.opentelemetry.io/otel/trace@") {
		t.Fatalf("nested module: %v", err)
	}
	backend["go.opentelemetry.io/otel/trace"] = versions["go.opentelemetry.io/otel/trace"]
	if err := CheckBackend(t.Context(), root, "news", backend, os.Environ()); err == nil || !strings.Contains(err.Error(), "unused module") {
		t.Fatalf("unused parent: %v", err)
	}
}
