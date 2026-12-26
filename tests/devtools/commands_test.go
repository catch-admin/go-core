package devtools_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.catchadmin.com/catchadmin"
	"go.catchadmin.com/catchadmin/plugin"
	laravel "go.laravel.com"
	"go.laravel.com/lang"
	"go.laravel.com/laraveltest"
)

func newClient(t *testing.T, root string, entries ...plugin.Entry) *laraveltest.Client {
	t.Helper()
	return laraveltest.New(t, laravel.Options{Packages: []laravel.Package{catchadmin.ServiceProvider(entries...)}},
		laraveltest.Env(map[string]string{"APP_BASE_PATH": root, "DATABASE_URL": "", "APP_LOCALE": "zh-CN"}))
}

func TestCommandRegistration(t *testing.T) {
	for _, env := range []string{"testing", "local", "production"} {
		t.Run(env, func(t *testing.T) {
			c := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{catchadmin.ServiceProvider()}},
				laraveltest.Env(map[string]string{"APP_ENV": env, "APP_DEBUG": "false", "APP_URL": "https://example.test", "DATABASE_URL": ""}))
			list := c.Command("list").AssertSuccessful().AssertOutputContains("catch:plugin:list").AssertOutputContains("catch:install")
			c.Command("catch:install --help").AssertSuccessful().AssertOutputContains("--skip-frontend").AssertOutputContains("--prod")
			for _, name := range []string{"agent:init", "inspect", "make:plugin", "plugin:install", "make:crud", "check", "gen:api", "gen:types", "snapshot", "check:upgrade"} {
				if env == "production" {
					list.AssertOutputMissing("catch:" + name)
				} else {
					list.AssertOutputContains("catch:" + name)
					c.Command("catch:" + name + " --help").AssertSuccessful().AssertOutputContains("--json")
				}
			}
		})
	}
}

func TestInstallPluginArguments(t *testing.T) {
	c := newClient(t, t.TempDir())
	c.Command("catch:plugin:install").AssertExitCode(2)
	result := c.Command("catch:plugin:install invalid --dry-run --json").AssertFailed().AssertOutputContains("invalid_source")
	if !json.Valid([]byte(result.Stdout)) {
		t.Fatalf("invalid installation report: %s", result.Stdout)
	}
}

func TestPluginGenerator(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	c.Command("catch:make:plugin --help").AssertSuccessful().AssertOutputContains("author or brand")
	c.Command("catch:make:plugin").AssertExitCode(2)
	for _, id := range []string{"../bad", "internal", "vendor", "main", "9bad", "type", "Upper", "core"} {
		c.Command("catch:make:plugin " + id + " --json").AssertFailed().AssertOutputContains("invalid_id").AssertOutputMissing("plugin_id_hint")
	}
	args := []string{"catch:make:plugin", "article", `--title=文章 "公告"`, "--json"}
	preview := c.CommandArgs(append(args, "--dry-run")).AssertSuccessful()
	var report struct {
		Files []struct {
			Path   string
			Action string
		}
		Issues []struct{ Level, Code, Path, Message string }
		DryRun bool `json:"dry_run"`
	}
	if err := json.Unmarshal([]byte(preview.Stdout), &report); err != nil || len(report.Files) != 7 || !report.DryRun {
		t.Fatalf("unexpected preview %s, %v", preview.Stdout, err)
	}
	if len(report.Issues) != 1 || report.Issues[0].Level != "warning" || report.Issues[0].Code != "plugin_id_hint" ||
		report.Issues[0].Path != "plugins/article/plugin.go" || !strings.Contains(report.Issues[0].Message, "jackarticle") {
		t.Fatalf("unexpected plugin ID hint: %+v", report.Issues)
	}
	if _, err := os.Stat(filepath.Join(root, "plugins")); !os.IsNotExist(err) {
		t.Fatalf("wrote during preview: %v", err)
	}
	c.CommandArgs(args).AssertSuccessful().AssertOutputContains("created").AssertOutputContains("plugin_id_hint")
	for _, f := range report.Files {
		if _, err := os.Stat(filepath.Join(root, f.Path)); err != nil || f.Action != "create" {
			t.Fatalf("%v: %v", f, err)
		}
	}
	entry := generatedText(t, root, "plugins/article/plugin.go")
	ops := generatedText(t, root, "plugins/article/operations.go")
	if !strings.Contains(entry, "Operations: operations()") || !strings.Contains(ops, "func operations() []plugin.Operation") {
		t.Fatalf("missing plugin contract registration:\n%s\n%s", entry, ops)
	}
	if !strings.Contains(entry, "//go:embed lang/*.json") || !strings.Contains(entry, "Locales:") {
		t.Fatalf("missing locale registration:\n%s", entry)
	}
	const key = "article.record.not_found"
	if !strings.Contains(generatedText(t, root, "plugins/article/articleerr/errors.go"), `api.NewError(http.StatusNotFound, "`+key+`")`) {
		t.Fatal("generated error must use the plugin namespace")
	}
	host := newClient(t, root, plugin.Entry{
		Manifest: plugin.Manifest{ID: "article", Version: "1.0.0"},
		Plugin:   plugin.Definition{Locales: os.DirFS(filepath.Join(root, "plugins/article"))},
	})
	if lang.Get(host.Context(), key) != "记录不存在" || lang.Get(lang.WithLocale(host.Context(), "en-US"), key) != "Record not found." {
		t.Fatal("generated locales did not resolve in the host")
	}
	result := c.CommandArgs(args).AssertSuccessful().AssertOutputMissing("plugin_id_hint")
	if strings.Count(result.Stdout, `"unchanged"`) != len(report.Files) {
		t.Fatal(result.Stdout)
	}
	c.Command("catch:make:plugin article --json").AssertFailed().AssertOutputContains("file_conflict")
	path := filepath.Join(root, "plugins/article/lang/en.json")
	const custom = `{"record.not_found":"Missing article."}`
	if err := os.WriteFile(path, []byte(custom), 0644); err != nil {
		t.Fatal(err)
	}
	c.CommandArgs(args).AssertFailed().AssertOutputContains("file_conflict").AssertOutputContains("lang/en.json")
	if got := generatedText(t, root, "plugins/article/lang/en.json"); got != custom {
		t.Fatalf("overwrote edited translation: %s", got)
	}
}

func TestPluginIDHint(t *testing.T) {
	c := newClient(t, t.TempDir())
	for _, flags := range []string{" --dry-run", ""} {
		c.Command("catch:make:plugin blog" + flags).AssertSuccessful().
			AssertOutputContains("warning plugin_id_hint plugins/blog/plugin.go").
			AssertOutputContains("jackblog")
	}
	c.Command("catch:make:plugin blog --dry-run").AssertSuccessful().AssertOutputMissing("plugin_id_hint")
}

func TestPluginCollisionStopsBatch(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "plugins", "article")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.go"), []byte("custom"), 0644); err != nil {
		t.Fatal(err)
	}
	c := newClient(t, root, plugin.Entry{Manifest: plugin.Manifest{ID: "registered", Version: "1.0.0"}})
	c.Command("catch:make:plugin registered --json").AssertFailed().AssertOutputContains("plugin_id_taken").AssertOutputMissing("plugin_id_hint")
	for _, flags := range []string{"--dry-run", ""} {
		c.Command("catch:make:plugin article --json " + flags).AssertFailed().AssertOutputContains("file_conflict").AssertOutputMissing("plugin_id_hint")
	}
	entries, err := os.ReadDir(dir)
	src, _ := os.ReadFile(filepath.Join(dir, "plugin.go"))
	if err != nil || len(entries) != 1 || string(src) != "custom" {
		t.Fatalf("unexpected edits: %v %v", entries, err)
	}
}

func TestRegisterPluginInAll(t *testing.T) {
	root := t.TempDir()
	const name = "plugins/plugins.go"
	src := `package plugins

import (
	p "go.catchadmin.com/catchadmin/plugin"
	"plugins/admin"
)

func All() []p.Entry {
	return []p.Entry{
		admin.Entry(), // keep
	}
}
`
	if err := os.MkdirAll(filepath.Join(root, "plugins"), 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	c := newClient(t, root)
	cmd := "catch:make:plugin article --register --json"
	c.Command(cmd + " --dry-run").AssertSuccessful().AssertOutputContains(name).AssertOutputMissing("bootstrap/app.go")
	if generatedText(t, root, name) != src {
		t.Fatal("dry run changed the plugin list")
	}
	c.Command(cmd).AssertSuccessful().AssertOutputContains("updated")
	c.Command(cmd).AssertSuccessful().AssertOutputMissing("updated")
	got := generatedText(t, root, name)
	for _, want := range []string{`"plugins/article"`, "admin.Entry(), // keep", "article.Entry(),"} {
		if strings.Count(got, want) != 1 {
			t.Fatalf("expected one %s in %s", want, got)
		}
	}

	custom := strings.Replace(src, "admin.Entry()", "custom()", 1)
	if err := os.WriteFile(path, []byte(custom), 0644); err != nil {
		t.Fatal(err)
	}
	c.Command("catch:make:plugin other --register --json").AssertFailed().AssertOutputContains("registration_conflict")
	if generatedText(t, root, name) != custom {
		t.Fatal("modified a custom plugin list")
	}
	if _, err := os.Stat(filepath.Join(root, "plugins/other")); !os.IsNotExist(err) {
		t.Errorf("unexpected plugin: %v", err)
	}
}

func TestRegisterPluginRequiresPluginList(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "bootstrap", "app.go")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	src := `package bootstrap

import (
	ca "go.catchadmin.com/catchadmin"
	"plugins/admin"
)

var provider = ca.ServiceProvider(admin.Entry()) // keep
`
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	c := newClient(t, root)
	for _, flags := range []string{" --dry-run", ""} {
		c.Command("catch:make:plugin article --register --json" + flags).AssertFailed().
			AssertOutputContains("read_failed").AssertOutputContains("plugins/plugins.go")
	}
	if generatedText(t, root, "bootstrap/app.go") != src {
		t.Fatal("modified bootstrap without a plugin list")
	}
	if _, err := os.Stat(filepath.Join(root, "plugins/article")); !os.IsNotExist(err) {
		t.Fatalf("unexpected plugin: %v", err)
	}
}
