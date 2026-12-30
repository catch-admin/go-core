package plugininstall

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"

	"go.catchadmin.com/catchadmin/internal/devtools/report"
	"go.catchadmin.com/catchadmin/internal/lifecycle"
	"go.catchadmin.com/catchadmin/plugin"
	"go.catchadmin.com/catchadmin/tests/testapp"
)

type githubTransport struct{ server *url.URL }

func (tr githubTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	req := r.Clone(r.Context())
	req.URL.Scheme, req.URL.Host = tr.server.Scheme, tr.server.Host
	return http.DefaultTransport.RoundTrip(req)
}

func mockGitHub(t *testing.T, archive []byte) *http.Client {
	t.Helper()
	sha := strings.Repeat("a", 40)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/articles/tags":
			fmt.Fprintf(w, `[{"name":"v2.0.0-rc.1","commit":{"sha":%q}},{"name":"v1.2.0","commit":{"sha":%q}},{"name":"v1.10.0","commit":{"sha":%q}}]`, sha, sha, sha)
		case "/acme/articles/archive/" + sha + ".zip":
			w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	u, _ := url.Parse(server.URL)
	return &http.Client{Transport: githubTransport{u}}
}

func testArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		header := &zip.FileHeader{Name: name}
		if body == "SYMLINK" {
			header.SetMode(os.ModeSymlink | 0777)
		}
		f, err := zw.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestGitHubPluginSource(t *testing.T) {
	for _, source := range []string{"https://example.org/a/b", "a/..", "a/b@main", "a/b@", "a/b@v1.0.0/../x", "../a/b"} {
		if _, err := parsePluginSource(source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
	client := mockGitHub(t, nil)
	for suffix, want := range map[string]string{"": "v1.10.0", "@v1.2.0": "v1.2.0", "@v2.0.0-rc.1": "v2.0.0-rc.1"} {
		p, err := parsePluginSource("Acme/articles" + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.resolve(t.Context(), client); err != nil || p.Tag != want {
			t.Fatalf("release %+v: %v", p, err)
		}
	}
	for name, body := range map[string]string{
		"../escape": "x", "lookup": "SYMLINK", "second/main.go": "x", "root/../escape": "x",
		"root/.git/config": "x", "root/sub/go.mod": "x", "root/.env": "x", "root/a\\b": "x",
		"root/web/node_modules/pkg/index.js": "x",
	} {
		p := githubRelease{Repository: "acme/articles", Commit: strings.Repeat("a", 40)}
		archive := testArchive(t, map[string]string{"root/plugin.go": "package sample", name: body})
		if err := p.download(t.Context(), mockGitHub(t, archive), t.TempDir()); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}

func TestPluginVersionProtection(t *testing.T) {
	before := []byte("module plugins\n\ngo 1.27\n\nrequire example.org/lib v1.2.0\nreplace example.org/local => ../local\n")
	for _, after := range []string{"require example.org/lib v1.3.0", "require example.org/lib v1.1.0", "require example.org/lib v1.3.0 // indirect"} {
		if _, _, err := mergeRequirements(before, []byte("module plugins\ngo 1.27\n"+after)); err == nil {
			t.Fatal("allowed version change")
		}
	}
	result, _, err := mergeRequirements(before, []byte("module plugins\ngo 1.27\nrequire example.org/new v1.0.0\n"))
	if err != nil || !bytes.Contains(result, []byte("example.org/lib v1.2.0")) || !bytes.Contains(result, []byte("=> ../local")) {
		t.Fatalf("%s: %v", result, err)
	}
}

func writeFixture(t *testing.T, root, name string, data []byte) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
}

const demoPlugin = `package article
import(
 "go.catchadmin.com/catchadmin/plugin"
 "example.org/fixture"
 "fmt"
)
func Entry()plugin.Entry{
 fmt.Println("registered")
 return plugin.Entry{Manifest:plugin.Manifest{ID:"article",Title:fixture.Title,Version:"1.10.0"}}
}`

func pluginHost(t *testing.T) (string, *Installer) {
	t.Helper()
	root := t.TempDir()
	core, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	req := fmt.Sprintf("go 1.27\nrequire go.catchadmin.com/catchadmin v0.0.0\nreplace go.catchadmin.com/catchadmin => %q\n", filepath.ToSlash(core))
	writeFixture(t, root, "go.mod", []byte("module app\n"+req+"require plugins v0.0.0\nreplace plugins => ./plugins\n"))
	writeFixture(t, root, "plugins/go.mod", []byte("module plugins\n"+req))
	writeFixture(t, root, "plugins/plugins.go", []byte(`package plugins
import "go.catchadmin.com/catchadmin/plugin"
func All() []plugin.Entry { return []plugin.Entry{} }
`))
	writeFixture(t, root, "main.go", []byte(`package main
import(
 "plugins"
 "go.catchadmin.com/catchadmin"
 laravel "go.laravel.com"
 "go.laravel.com/db"
 "go.laravel.com/db/mysql"
 "go.laravel.com/db/postgres"
 "go.laravel.com/db/sqlite"
)
func main(){
 laravel.Run(laravel.Options{Drivers:[]db.Driver{mysql.Driver,postgres.Driver,sqlite.Driver},Packages:[]laravel.Package{catchadmin.ServiceProvider(plugins.All()...)}})
}`))
	proxy := t.TempDir()
	const mod = "module example.org/fixture\ngo 1.27\n"
	const prefix = "example.org/fixture/@v/"
	writeFixture(t, proxy, prefix+"list", []byte("v1.0.0\n"))
	writeFixture(t, proxy, prefix+"v1.0.0.mod", []byte(mod))
	writeFixture(t, proxy, prefix+"v1.0.0.info", []byte(`{"Version":"v1.0.0","Time":"2025-06-01T00:00:00Z"}`))
	writeFixture(t, proxy, prefix+"v1.0.0.zip", testArchive(t, map[string]string{
		"example.org/fixture@v1.0.0/go.mod":     mod,
		"example.org/fixture@v1.0.0/fixture.go": "package fixture\nconst Title=\"Article\"\n",
	}))
	catalog, err := plugin.NewCatalog()
	if err != nil {
		t.Fatal(err)
	}
	upstream, err := exec.Command("go", "env", "GOPROXY").Output()
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "APP_ENV=testing", "APP_BASE_PATH="+root, "GOWORK=off",
		"GOPROXY=file://"+filepath.ToSlash(proxy)+","+strings.TrimSpace(string(upstream)), "GONOSUMDB=example.org/fixture")
	return root, &Installer{State: lifecycle.New(catalog), Env: env}
}

func demoClient(t *testing.T, entry string) *http.Client {
	return mockGitHub(t, testArchive(t, map[string]string{
		"project/plugin.go": entry, "project/operations.go": "package article", "project/web/pages/index.vue": "<template/>",
		"project/web/package.json": "{}",
	}))
}

func TestInstallPreviewAndRollback(t *testing.T) {
	root, installer := pluginHost(t)
	source := githubRelease{Repository: "acme/articles"}
	client := demoClient(t, demoPlugin)
	initial, err := pluginDigest(root)
	if err != nil {
		t.Fatal(err)
	}
	preview := &report.Report{DryRun: true}
	installer.fetchPlugin(t.Context(), root, client, source, preview)
	if preview.Failed() || !preview.Data.(*installInfo).Frontend || !slices.Contains(preview.Data.(*installInfo).Modules, "example.org/fixture@v1.0.0") {
		t.Fatalf("preview: %+v %+v", preview.Issues, preview.Data)
	}
	if data, err := json.Marshal(preview); err != nil || !bytes.Contains(data, []byte(`"tag":"v1.10.0"`)) {
		t.Fatalf("bad JSON %s: %v", data, err)
	}
	if after, _ := pluginDigest(root); after != initial {
		t.Fatal("preview wrote files")
	}
	bad := &report.Report{}
	installer.fetchPlugin(t.Context(), root, demoClient(t, strings.Replace(demoPlugin, "1.10.0", "1.0.0", 1)), source, bad)
	if !bad.Failed() || bad.Issues[0].Code != "manifest_mismatch" {
		t.Fatalf("expected manifest mismatch, got %+v", bad.Issues)
	}
	if after, _ := pluginDigest(root); after != initial {
		t.Fatal("failed load changed host")
	}
	missing := &report.Report{}
	entry := strings.Replace(demoPlugin, `ID:"article"`, `ID:"article",Requires:map[string]string{"missing":"*"}`, 1)
	check := &report.Report{DryRun: true}
	installer.fetchPlugin(t.Context(), root, demoClient(t, entry), source, check)
	if check.Failed() || len(check.Issues) != 1 || check.Issues[0].Code != "missing_dependency" || !slices.Equal(check.Data.(*installInfo).Requires, []string{"missing"}) {
		t.Fatalf("expected missing plugin in preview: %+v", check.Issues)
	}
	installer.fetchPlugin(t.Context(), root, demoClient(t, entry), source, missing)
	if !missing.Failed() || !strings.Contains(missing.Issues[0].Message, "missing plugin missing") {
		t.Fatalf("expected dependency diagnostic: %+v", missing.Issues)
	}
	if after, _ := pluginDigest(root); after != initial {
		t.Fatal("missing dependency changed host")
	}
	original := installer.State
	catalog, err := plugin.NewCatalog(plugin.Entry{Manifest: plugin.Manifest{ID: "article", Version: "1.0.0"}})
	if err != nil {
		t.Fatal(err)
	}
	installer.State = lifecycle.New(catalog)
	taken := &report.Report{}
	installer.fetchPlugin(t.Context(), root, client, source, taken)
	if !taken.Failed() || taken.Issues[0].Code != "plugin_id_taken" {
		t.Fatalf("expected ID conflict: %+v", taken.Issues)
	}
	installer.State = original
	writeFixture(t, root, "plugins/article/local.txt", []byte("local"))
	conflict := &report.Report{}
	installer.fetchPlugin(t.Context(), root, client, source, conflict)
	if !conflict.Failed() || conflict.Issues[0].Code != "file_conflict" {
		t.Fatalf("expected file conflict: %+v", conflict.Issues)
	}
}

// The child process commits outside the test app's transaction.
func installContext(t *testing.T, ctx context.Context, installer *Installer) context.Context {
	t.Helper()
	testURL := config.From(ctx).Database.URL
	installer.Env = append(installer.Env, "DATABASE_URL="+testURL)
	conn, err := db.Open(db.Config{URL: testURL}, testapp.Drivers()...)
	if err != nil {
		t.Fatal(err)
	}
	ctx = conn.Context(ctx)
	t.Cleanup(func() {
		defer conn.Close()
		if _, err := db.Table("catchadmin_plugins").WhereEq("plugin_id", "article").Delete(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	return ctx
}

func TestInstallWithoutFrontendPackage(t *testing.T) {
	app := testapp.SharedDatabase(t, laravel.Options{Migrations: lifecycle.Migrations})
	root, installer := pluginHost(t)
	ctx := installContext(t, app.Context(), installer)
	client := mockGitHub(t, testArchive(t, map[string]string{
		"project/plugin.go": demoPlugin, "project/operations.go": "package article",
		"project/web/pages/index.vue": "<template/>",
	}))
	result := &report.Report{}
	installer.fetchPlugin(ctx, root, client, githubRelease{Repository: "acme/articles"}, result)
	if result.Failed() || result.Data.(*installInfo).Frontend || result.Data.(*installInfo).Status != "installed" {
		t.Fatalf("install without package.json: %+v %+v", result.Issues, result.Data)
	}
}

func TestFrontendFailureBeforeActivation(t *testing.T) {
	app := testapp.SharedDatabase(t, laravel.Options{Migrations: lifecycle.Migrations})
	root, installer := pluginHost(t)
	ctx := installContext(t, app.Context(), installer)
	// The fixture has no frontend directory, so pnpm cannot start.
	result := &report.Report{}
	installer.fetchPlugin(ctx, root, demoClient(t, demoPlugin), githubRelease{Repository: "acme/articles"}, result)
	if !result.Failed() || result.Issues[0].Code != "frontend_install_failed" {
		t.Fatalf("expected frontend failure: %+v", result.Issues)
	}
	info := result.Data.(*installInfo)
	if info.Status != "incomplete" || len(info.Migrations) != 0 || len(info.Enabled) != 0 {
		t.Fatalf("unexpected install progress: %+v", info)
	}
	if _, err := os.Stat(filepath.Join(root, "plugins/article/web/package.json")); err != nil {
		t.Fatal(err)
	}
	app.AssertDatabaseCount("catchadmin_plugins", 0)
}

func TestInstallAndRetry(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(bin, "pnpm"), []byte(`#!/bin/sh
test -z "$DATABASE_URL" || exit 2
echo "$*" >> pnpm.log
test ! -f fail
`), 0755); err != nil {
		t.Fatal(err)
	}
	app := testapp.SharedDatabase(t, laravel.Options{Migrations: lifecycle.Migrations})
	root, installer := pluginHost(t)
	ctx := installContext(t, app.Context(), installer)
	writeFixture(t, root, "frontend/package.json", []byte("{}"))
	work := filepath.Join(root, "go.work")
	writeFixture(t, root, "go.work", []byte("go 1.27\nuse (\n .\n ./plugins\n)\n"))
	// Ignore an unrelated module override but retain the host's build tags.
	main, err := os.ReadFile(filepath.Join(root, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "main.go", append([]byte("//go:build installfixture\n\n"), main...))
	installer.Env = append(installer.Env, "GOWORK="+work, "GOFLAGS=-modfile=absent.mod -tags=installfixture")
	source := githubRelease{Repository: "acme/articles"}
	const pins = `Dependencies:plugin.Dependencies{Backend:map[string]string{"example.org/fixture":"v1.0.0"}}`
	client := demoClient(t, strings.Replace(demoPlugin, `ID:"article"`, `ID:"article",`+pins, 1))
	result := &report.Report{}
	installer.fetchPlugin(ctx, root, client, source, result)
	if result.Failed() || !slices.Equal(result.Data.(*installInfo).Enabled, []string{"article"}) {
		t.Fatalf("install: %+v %+v", result.Issues, result.Data)
	}
	app.AssertDatabaseCount("catchadmin_plugins", 1)
	const command = "--filter ../plugins/article/web --fail-if-no-match install --no-frozen-lockfile --ignore-scripts\n"
	log := filepath.Join(root, "frontend/pnpm.log")
	if data, err := os.ReadFile(log); err != nil || string(data) != command {
		t.Fatalf("frontend install: %q %v", data, err)
	}
	for _, file := range []string{"go.mod", "plugins/go.mod", "go.sum", "plugins/go.sum"} {
		data, err := os.ReadFile(filepath.Join(root, file))
		if err != nil || !bytes.Contains(data, []byte("example.org/fixture v1.0.0")) {
			t.Fatalf("dependency not added to %s: %v", file, err)
		}
	}
	catalog, err := plugin.NewCatalog(plugin.Entry{Manifest: plugin.Manifest{
		ID: "article", Version: "1.10.0",
		Dependencies: plugin.Dependencies{Backend: map[string]string{"example.org/fixture": "v1.0.0"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	installer.State = lifecycle.New(catalog)
	target := filepath.Join(root, "plugins/article")
	writeFixture(t, target, "web/node_modules/.pnpm/pkg/index.js", []byte("generated"))
	if digest, err := pluginDigest(target); err != nil || digest == result.Data.(*installInfo).Digest {
		t.Fatalf("rollback digest must include generated files: %v", err)
	}
	modules := filepath.Join(target, "web/node_modules")
	if err := os.Symlink(filepath.Join(".pnpm", "pkg"), filepath.Join(modules, "pkg")); err != nil {
		t.Fatal(err)
	}
	mod, err := os.ReadFile(filepath.Join(root, "plugins/go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "plugins/go.mod", bytes.ReplaceAll(mod, []byte("example.org/fixture v1.0.0"), []byte("example.org/fixture v1.0.1")))
	drift := &report.Report{}
	installer.fetchPlugin(ctx, root, client, source, drift)
	if !drift.Failed() || drift.Issues[0].Code != "module_resolution_failed" {
		t.Fatalf("module drift before frontend retry: %+v", drift.Issues)
	}
	writeFixture(t, root, "plugins/go.mod", mod)
	writeFixture(t, root, "frontend/fail", nil)
	failed := &report.Report{}
	installer.fetchPlugin(ctx, root, client, source, failed)
	if !failed.Failed() || failed.Issues[0].Code != "frontend_install_failed" || failed.Data.(*installInfo).Status != "incomplete" {
		t.Fatalf("frontend failure: %+v", failed)
	}
	if err := os.Remove(filepath.Join(root, "frontend/fail")); err != nil {
		t.Fatal(err)
	}
	retry := &report.Report{}
	installer.fetchPlugin(ctx, root, client, source, retry)
	if retry.Failed() || len(retry.Data.(*installInfo).Enabled) != 0 {
		t.Fatalf("retry: %+v", retry.Issues)
	}
	writeFixture(t, target, "web/package.json", []byte(`{"private":true}`))
	modified := &report.Report{}
	installer.fetchPlugin(ctx, root, client, source, modified)
	if !modified.Failed() || modified.Issues[0].Code != "local_changes" {
		t.Fatalf("expected local changes: %+v", modified.Issues)
	}
	if data, err := os.ReadFile(log); err != nil || string(data) != strings.Repeat(command, 3) {
		t.Fatalf("frontend retries: %q %v", data, err)
	}
}

func TestInstallUsesExistingHostVersion(t *testing.T) {
	root, installer := pluginHost(t)
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "go.mod", append(mod, []byte("require example.org/fixture v0.9.0\n")...))
	var proxy string
	for _, v := range installer.Env {
		if strings.HasPrefix(v, "GOPROXY=file://") {
			proxy, _, _ = strings.Cut(strings.TrimPrefix(v, "GOPROXY=file://"), ",")
		}
	}
	if proxy == "" {
		t.Fatal("missing fixture proxy")
	}
	const prefix = "example.org/fixture/@v/"
	const file = "module example.org/fixture\ngo 1.27\n"
	writeFixture(t, proxy, prefix+"list", []byte("v0.9.0\nv1.0.0\n"))
	writeFixture(t, proxy, prefix+"v0.9.0.mod", []byte(file))
	writeFixture(t, proxy, prefix+"v0.9.0.info", []byte(`{"Version":"v0.9.0","Time":"2024-06-01T00:00:00Z"}`))
	writeFixture(t, proxy, prefix+"v0.9.0.zip", testArchive(t, map[string]string{
		"example.org/fixture@v0.9.0/go.mod":     file,
		"example.org/fixture@v0.9.0/fixture.go": "package fixture\nconst Title=\"Article\"\n",
	}))
	r := &report.Report{DryRun: true}
	installer.fetchPlugin(t.Context(), root, demoClient(t, demoPlugin), githubRelease{Repository: "acme/articles"}, r)
	if r.Failed() || !slices.Contains(r.Data.(*installInfo).Modules, "example.org/fixture@v0.9.0") {
		t.Fatalf("existing host version ignored: %+v %+v", r.Issues, r.Data)
	}
}
