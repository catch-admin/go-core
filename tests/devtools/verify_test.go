package devtools_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"go.catchadmin.com/catchadmin/plugin"
)

func TestVerifyUsesSelectedModuleAndReportsFailedTests(t *testing.T) {
	t.Setenv("CATCHADMIN_VERIFY_RUNNING", "")
	t.Setenv("GOWORK", "off")
	c := inspectHost(t, map[string]string{
		"go.mod":      "module host\n\ngo 1.27\n",
		"main.go":     "package main\nfunc main() {}\n",
		"core/go.mod": "module core\n\ngo 1.27\n",
		"core/core_test.go": `package core
import "testing"
func TestCore(t *testing.T){ t.Fatal("core") }`,
		"plugins/go.mod": "module plugins\n\ngo 1.27\n",
		"plugins/news/news_test.go": `package news
import "testing"
func TestNews(t *testing.T){ t.Fatal("sensitive-test-log") }`,
		"plugins/other/other_test.go": `package other
import "testing"
func TestUnrelated(t *testing.T){ t.Fatal("other") }`,
	}, plugin.Entry{Manifest: plugin.Manifest{ID: "news", Version: "1.0.0"}})
	c.Command("catch:check --plugin=news --json").AssertSuccessful().AssertOutputMissing("verification")
	c.Command("catch:check --dry-run --json").AssertFailed().AssertOutputContains("invalid_filter")
	c.Command("catch:check --verify --plugin=missing --json").AssertFailed().
		AssertOutputContains("unknown_plugin").AssertOutputMissing("verification")
	c.Command("catch:check --verify --dry-run --json").AssertSuccessful().
		AssertOutputMissing(`"dir":"core"`).AssertOutputContains(`"name":"go_test","dir":"plugins"`)
	c.Command("catch:check --verify --plugin=news --dry-run --json").AssertSuccessful().
		AssertOutputContains(`"status":"planned"`).AssertOutputContains(`"command":["go","test","-count=1","-fullpath","-json","./news/..."]`).
		AssertOutputMissing("TestNews")
	result := c.Command("catch:check --verify --plugin=news --json").AssertFailed().
		AssertOutputContains("go_test_failed").AssertOutputContains("TestNews").AssertOutputContains(`"tests":1`).
		AssertOutputContains("plugins/news/news_test.go").AssertOutputContains(`"line":3`).
		AssertOutputMissing("TestCore").AssertOutputMissing("TestUnrelated").AssertOutputMissing("sensitive-test-log")
	if !json.Valid([]byte(result.Stdout)) {
		t.Fatalf("expected a single report: %s", result.Stdout)
	}
	t.Setenv("CATCHADMIN_VERIFY_RUNNING", "1")
	c.Command("catch:check --verify --json").AssertFailed().AssertOutputContains("recursive_verification")
}

func TestVerifyTypesAndButtons(t *testing.T) {
	t.Setenv("CATCHADMIN_VERIFY_RUNNING", "")
	root := t.TempDir()
	c := newClient(t, root, plugin.Entry{Manifest: plugin.Manifest{ID: "news", Version: "1.0.0", Permissions: []string{"news.edit"}}})
	const cmd = "catch:check --verify --plugin=news --json"
	c.Command(cmd).AssertSuccessful().AssertOutputContains("No generated API types")
	c.Command("catch:gen:types --plugin=news --json").AssertSuccessful()
	c.Command(cmd).AssertSuccessful().AssertOutputContains(`"name":"api_types","dir":"plugins/news","status":"passed"`)
	name := filepath.Join(root, "plugins/news/web/types/api.generated.ts")
	if err := os.WriteFile(name, []byte("stale"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "plugins/news/web/form.vue"), []byte(
		"<button v-if=\"hasAction('news.edit')\" />\n<button v-if=\"hasAction('news.missing')\" />"), 0644); err != nil {
		t.Fatal(err)
	}
	c.Command(cmd).AssertFailed().AssertOutputContains("api_types_stale").
		AssertOutputContains("unknown_button_permission").AssertOutputContains("news.missing").
		AssertOutputContains(`"line":2`).AssertOutputMissing("news.edit").AssertOutputContains(`"files":[]`)
	if data, err := os.ReadFile(name); err != nil || string(data) != "stale" {
		t.Fatal("verification overwrote generated output")
	}
}

func TestMissingImportedAPITypes(t *testing.T) {
	t.Setenv("CATCHADMIN_VERIFY_RUNNING", "")
	root := t.TempDir()
	c := newClient(t, root, plugin.Entry{Manifest: plugin.Manifest{ID: "news", Version: "1.0.0"}})
	dir := filepath.Join(root, "plugins/news/web/api")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "news.ts"), []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	const cmd = "catch:check --plugin=news --json"
	write(`// import type { Operations } from '../types/api.generated'
/*
import type { Operations } from '../types/api.generated'
*/
const example = "import('../types/api.generated')"
import type { Item } from './manual'`)
	c.Command(cmd).AssertSuccessful()
	c.Command(cmd + " --verify --dry-run").AssertSuccessful().AssertOutputContains("No generated API types")
	for _, src := range []string{
		"import type { Operations } from '../types/api.generated'",
		"export { type Operations } from '../types/api.generated.ts'",
		"import{type Operations}from'../types/api.generated'",
		"import type{Operations}from'../types/api.generated'",
		"type API = import('../types/api.generated').Operations",
		"export type * from '../types/api.generated'",
		"import '../types/api.generated'",
	} {
		write(src)
		for _, flags := range []string{"", " --verify --dry-run", " --verify"} {
			c.Command(cmd + flags).AssertFailed().AssertOutputContains("api_types_missing").
				AssertOutputContains("plugins/news/web/types/api.generated.ts").AssertOutputContains("catch:gen:types --plugin=news")
		}
	}
	c.Command("catch:gen:types --plugin=news --json").AssertSuccessful()
	c.Command(cmd + " --verify --dry-run").AssertSuccessful().AssertOutputMissing("api_types_missing")
}

func TestVerifyFrontendCommands(t *testing.T) {
	t.Setenv("CATCHADMIN_VERIFY_RUNNING", "")
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX package manager fixture")
	}
	bin := t.TempDir()
	executable := filepath.Join(bin, "pnpm")
	if err := os.WriteFile(executable, []byte(`#!/bin/sh
echo 'private-build-log'
[ -z "$VERIFY_HOST_ONLY" ] || exit 3
[ "$1" = "run" ] || exit 2
case "$2" in
  type-check) echo 'src/Form.vue(4,12): error TS2322: confidential-value' >&2; exit 1 ;;
  build|test:access) exit 0 ;;
  lint) exit 1 ;;
  *) exit 2 ;;
esac
`), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	c := inspectHost(t, map[string]string{
		"web/package.json":        `{"packageManager":"npm@11","scripts":{"build":"unused"}}`,
		"frontend/package.json":   `{"scripts":{"type-check":"vue-tsc","build":"vite build","test:access":"node --test","lint":"eslint","publish":"secret-script"}}`,
		"frontend/pnpm-lock.yaml": "",
	})
	// Simulate the variables added by App.Run after command registration.
	t.Setenv("VERIFY_HOST_ONLY", "from-dotenv")
	c.Command("catch:check --verify --dry-run --json").AssertSuccessful().
		AssertOutputMissing(`"dir":"web"`).AssertOutputContains(`"dir":"frontend"`).AssertOutputMissing("TS2322").AssertOutputMissing("secret-script")
	c.Command("catch:check --verify --json").AssertFailed().
		AssertOutputContains(`"path":"frontend/src/Form.vue"`).AssertOutputContains(`"line":4,"column":12`).
		AssertOutputContains("TS2322").AssertOutputContains(`"command":["pnpm","run","build"],"status":"passed"`).
		AssertOutputContains(`"command":["pnpm","run","test:access"],"status":"passed"`).
		AssertOutputContains(`"command":["pnpm","run","lint"],"status":"failed"`).AssertOutputContains("frontend_lint_failed").
		AssertOutputMissing("private-build-log").AssertOutputMissing("confidential-value")
}

func TestVerifyPluginAndFrontendLayout(t *testing.T) {
	c := inspectHost(t, map[string]string{
		"plugins/news/web/pages/post/index.vue": "<template />",
		"frontend/src/views/home.vue":           "<template />",
		"plugins/go.mod":                        "module plugins\n\ngo 1.27\n",
		"frontend/package.json":                 `{"packageManager":"npm@11","scripts":{"types:check":"tsc --noEmit","build":"vite build","test:access":"node --test","lint":"eslint"}}`,
	}, plugin.Entry{Manifest: plugin.Manifest{ID: "news", Version: "1.0.0", Menus: []plugin.Menu{
		{Name: "Posts", Title: "Posts", Path: "/posts", Component: "/plugins/news/post"},
		{Name: "Home", Title: "Home", Path: "/home", Component: "/home"},
	}}})
	c.Command("catch:gen:types --plugin=news --json").AssertSuccessful().AssertOutputContains("plugins/news/web/types/api.generated.ts")
	c.Command("catch:check --verify --plugin=news --dry-run --json").AssertSuccessful().
		AssertOutputContains(`"components":2`).AssertOutputContains(`"name":"permissions","dir":"plugins/news","status":"passed"`).
		AssertOutputContains(`"name":"api_types","dir":"plugins/news","status":"passed"`).
		AssertOutputContains(`"name":"go_test","dir":"plugins"`).AssertOutputContains(`"command":["npm","run","types:check"]`).
		AssertOutputMissing("frontend_test").AssertOutputMissing("frontend_lint")
}

func TestVerifyOnlyChecksAdminFrontend(t *testing.T) {
	c := inspectHost(t, map[string]string{
		"go.mod":                "module host\ngo 1.27\n",
		"frontend/package.json": `{"packageManager":"pnpm@9","scripts":{"build":"vite build && vue-tsc --noEmit"}}`,
		"package.json":          `{"packageManager":"npm@11","scripts":{"build":"unrelated"}}`,
	})
	c.Command("catch:check --verify --dry-run --json").AssertSuccessful().
		AssertOutputContains("typecheck_and_build").AssertOutputMissing(`"command":["npm"`).AssertOutputContains("No plugins/go.mod.")
	c = inspectHost(t, map[string]string{
		"web/src/views/home.vue": "<template />",
		"src/views/home.vue":     "<template />",
	}, plugin.Entry{Manifest: plugin.Manifest{ID: "news", Version: "1.0.0", Menus: []plugin.Menu{
		{Name: "Home", Title: "Home", Path: "/home", Component: "/home"},
	}}})
	c.Command("catch:check --json").AssertFailed().AssertOutputContains("missing_component").AssertOutputContains("frontend/src/views/home")
}

func TestVerifySkipsButtonsWithoutPluginWeb(t *testing.T) {
	c := inspectHost(t, map[string]string{"plugins/news/plugin.go": "package news"}, plugin.Entry{Manifest: plugin.Manifest{ID: "news", Version: "1.0.0"}})
	c.Command("catch:check --verify --plugin=news --dry-run --json").AssertSuccessful().
		AssertOutputContains(`"name":"permissions","dir":"plugins/news","status":"skipped"`)
}
