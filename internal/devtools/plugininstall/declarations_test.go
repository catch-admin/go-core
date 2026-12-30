package plugininstall

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.catchadmin.com/catchadmin/internal/devtools/report"
	"go.catchadmin.com/catchadmin/internal/lifecycle"
	"go.catchadmin.com/catchadmin/plugin"
)

func readPreview(info *installInfo, dir string) error {
	manifest, err := info.readPackage(dir)
	if err != nil {
		return err
	}
	return info.previewPlugins(manifest)
}

func TestPreviewManifestDeclarations(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, "operations.go", []byte("package article"))
	writeFixture(t, dir, "web/package.json", []byte(`{"dependencies":{"ui":"^1.0.0"},"devDependencies":{"dev":"*"}}`))
	const source = `package article
import p "go.catchadmin.com/catchadmin/plugin"
var unused = p.Manifest{Requires: map[string]string{"unrelated":"*"}}
func Entry() p.Entry {
	m := p.Manifest{
		ID: "article", Version: "1.0.0", Menus: menus(),
		Requires: map[string]string{"admin":"^1.0.0", "member":"*"},
		Dependencies: p.Dependencies{
			Plugins: map[string]string{"admin":" ^1.0.0 ", "publisher":"*"},
			Backend: map[string]string{"example.org/fixture":"v1.0.0"},
		},
	}
	m.Permissions = append(m.Permissions, "article.read")
	return p.Entry{Manifest:m}
}`
	read := func(src string) (*installInfo, error) {
		t.Helper()
		writeFixture(t, dir, "plugin.go", []byte(src))
		info := &installInfo{}
		return info, readPreview(info, dir)
	}
	info, err := read(source)
	if err != nil || !slices.Equal(info.Requires, []string{"admin", "member", "publisher"}) ||
		!maps.Equal(info.Dependencies.Plugins, map[string]string{"admin": "^1.0.0", "member": "*", "publisher": "*"}) ||
		!maps.Equal(info.Dependencies.Backend, map[string]string{"example.org/fixture": "v1.0.0"}) ||
		!info.Frontend || !maps.Equal(info.FrontendDependencies, map[string]string{"ui": "^1.0.0"}) {
		t.Fatalf("preview: %+v %v", info, err)
	}
	catalog, err := plugin.NewCatalog(plugin.Entry{Manifest: plugin.Manifest{ID: "admin", Version: "2.0.0"}})
	if err != nil {
		t.Fatal(err)
	}
	r := &report.Report{DryRun: true}
	info.checkDependencies(catalog, r)
	if !r.Failed() || r.Issues[0].Code != "dependency_conflict" {
		t.Fatalf("version conflict: %+v", r.Issues)
	}
	for _, tc := range []struct{ old, next, want string }{
		{`" ^1.0.0 "`, `"^2.0.0"`, "conflicts"},
		{`"v1.0.0"`, `version()`, "plugin.go:"},
		{`map[string]string{"example.org/fixture":"v1.0.0"}`, `modules()`, "Dependencies.Backend"},
		{`"v1.0.0"`, `"latest"`, "invalid backend dependency"},
		{"return p.Entry", "m.Dependencies.Backend = modules(); return p.Entry", "Dependencies.Backend"},
	} {
		_, err := read(strings.Replace(source, tc.old, tc.next, 1))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %s", tc.next, err, tc.want)
		}
	}
}

func TestDynamicRequiresUsesCompiledManifest(t *testing.T) {
	const source = `package article
import p "go.catchadmin.com/catchadmin/plugin"
func Entry() p.Entry {
	entry := p.Entry{Manifest:p.Manifest{ID:"article",Version:"1.0.0",
		Requires:map[string]string{"legacy":"^2.0.0"}}}
	entry.Manifest.Requires = resolve()
	return entry
}`
	dir := t.TempDir()
	writeFixture(t, dir, "plugin.go", []byte(source))
	writeFixture(t, dir, "operations.go", []byte("package article"))
	info := &installInfo{githubRelease: githubRelease{Tag: "v1.0.0"}}
	if err := readPreview(info, dir); err != nil || !slices.Equal(info.Requires, []string{"legacy"}) {
		t.Fatalf("preview: %+v, %v", info, err)
	}
	catalog, err := plugin.NewCatalog(
		plugin.Entry{Manifest: plugin.Manifest{ID: "member", Version: "1.0.0"}},
		plugin.Entry{Manifest: plugin.Manifest{ID: "article", Version: "1.0.0", Requires: map[string]string{"member": "*"}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	installer := &Installer{State: lifecycle.New(catalog)}
	r := &report.Report{}
	if !installer.validRelease(t.Context(), dir, info, r) || !slices.Equal(info.Requires, []string{"member"}) ||
		!maps.Equal(info.Dependencies.Plugins, map[string]string{"member": "*"}) {
		t.Fatalf("compiled dependencies: %+v, %+v", info, r.Issues)
	}
}

func TestLockedRetryChecksManifestBeforeActivation(t *testing.T) {
	root, installer := pluginHost(t)
	client := demoClient(t, demoPlugin)
	release := githubRelease{Repository: "acme/articles"}
	if err := release.resolve(t.Context(), client); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "plugins", "article")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := release.download(t.Context(), client, dir); err != nil {
		t.Fatal(err)
	}
	lock, err := report.PrettyJSON(map[string]githubRelease{"article": release})
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, pluginLock, lock)
	for _, m := range []plugin.Manifest{
		{ID: "article", Version: "1.0.0"},
		{ID: "article", Version: "1.10.0", Dependencies: plugin.Dependencies{Backend: map[string]string{"example.org/fixture": "v1.0.0"}}},
	} {
		catalog, err := plugin.NewCatalog(plugin.Entry{Manifest: plugin.Manifest{ID: "admin", Version: "1.0.0"}}, plugin.Entry{Manifest: m})
		if err != nil {
			t.Fatal(err)
		}
		installer.State = lifecycle.New(catalog)
		for _, dry := range []bool{true, false} {
			r := &report.Report{DryRun: dry}
			installer.fetchPlugin(t.Context(), root, client, release, r)
			if !r.Failed() || r.Issues[0].Code != "manifest_mismatch" {
				t.Fatalf("manifest %+v, dry=%t: %+v", m, dry, r.Issues)
			}
		}
	}
	catalog, err := plugin.NewCatalog(
		plugin.Entry{Manifest: plugin.Manifest{ID: "admin", Version: "1.0.0"}},
		plugin.Entry{Manifest: plugin.Manifest{ID: "article", Version: "1.10.0", Requires: map[string]string{"admin": "*"}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	installer.State = lifecycle.New(catalog)
	preview := &report.Report{DryRun: true}
	installer.fetchPlugin(t.Context(), root, client, release, preview)
	if preview.Failed() || !slices.Equal(preview.Data.(*installInfo).Requires, []string{"admin"}) {
		t.Fatalf("locked preview must use the catalog: %+v", preview)
	}
}

func TestManifestPreviewUsesSimpleDeclarations(t *testing.T) {
	const header = `package article
import p "go.catchadmin.com/catchadmin/plugin"
func other() { m.Dependencies.Backend = resolve() }
func Entry() p.Entry {
	ignored := p.Manifest{Requires:map[string]string{"ignored":"*"}}
	_ = func() p.Entry { return p.Entry{Manifest:ignored} }
`
	const first = `p.Entry{Manifest:p.Manifest{Requires:map[string]string{"first":"*"}}}`
	const last = `p.Entry{Manifest:p.Manifest{Requires:map[string]string{"last":"*"}}}`
	const pinned = `p.Entry{Manifest:p.Manifest{Dependencies:p.Dependencies{Backend:map[string]string{"example.org/fixture":"v1.0.0"}}}}`
	for _, tc := range []struct {
		name, body string
		ids        []string
		invalid    bool
	}{
		{"inline", "return " + last, []string{"last"}, false},
		{"permissions", "e := " + last + "; e.Manifest.Permissions = permissions(); return e", []string{"last"}, false},
		{"helper", "e := " + last + "; registerResources(&e); return e", []string{"last"}, false},
		{"closure", "e := " + last + "; func(){e.Manifest.Requires = resolve()}(); return e", []string{"last"}, false},
		{"reassigned pins", "e := " + pinned + "; e = " + last + "; return e", nil, true},
		{"unrelated options", `e:=` + last + `;e=build(options{Backend:"local"});return e`, []string{"last"}, false},
		{"unrelated", "ignored.Dependencies.Backend = resolve(); return " + last, []string{"last"}, false},
		{"ambiguous pins", "if condition() {return " + first + "}; return " + pinned, nil, true},
		{"first branch pinned", "if condition() {return " + pinned + "}; return " + first, nil, true},
		{"overwritten pins", "e := " + pinned + "; e.Manifest.Dependencies.Backend[\"example.org/fixture\"]=version(); return e", nil, true},
		{"parentheses", "e := " + pinned + "; return (e)", nil, false},
		{"branch local", "if condition() {e:=" + pinned + ";return e};return " + first, nil, true},
		{"assigned manifest", "var m p.Manifest; m=p.Manifest{Dependencies:p.Dependencies{Backend:versions()}};return p.Entry{Manifest:m}", nil, true},
		{"conditional backend", "e:=" + last + "; if condition(){e.Manifest.Dependencies.Backend=modules()};return e", nil, true},
		{"conditional modules", "e:=" + last + "; if condition(){e.Manifest.Dependencies=deps()};return e", nil, true},
		{"shadow", "e:=" + last + "; if condition(){ e:=p.Entry{};e.Manifest.Dependencies.Backend=nil };return e", []string{"last"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFixture(t, dir, "operations.go", []byte("package article"))
			writeFixture(t, dir, "plugin.go", []byte(header+tc.body+"}"))
			info := &installInfo{}
			err := readPreview(info, dir)
			if tc.invalid {
				if err == nil || !strings.Contains(err.Error(), "Dependencies.Backend") {
					t.Fatalf("ambiguous pins: %v", err)
				}
				return
			}
			if tc.name == "parentheses" && info.Dependencies.Backend["example.org/fixture"] != "v1.0.0" {
				t.Fatalf("missing backend pin: %+v", info)
			}
			if err != nil || !slices.Equal(info.Requires, tc.ids) {
				t.Fatalf("preview: %+v %v", info, err)
			}
		})
	}
}

func TestAmbiguousBackendAndUnrelatedManifests(t *testing.T) {
	const header = `package article
import p "go.catchadmin.com/catchadmin/plugin"
`
	const backend = `p.Manifest{ID:"article",Dependencies:p.Dependencies{Backend:versions()}}`
	dir := t.TempDir()
	writeFixture(t, dir, "operations.go", []byte("package article"))
	for _, body := range []string{
		`func Entry() p.Entry {e:=p.Entry{Manifest:p.Manifest{ID:"article"}}; e.Manifest=` + backend + `;return e}`,
		`func Entry() (e p.Entry) { e.Manifest.Dependencies.Backend = versions(); return }`,
		`func Entry() (e p.Entry) { e.Manifest=` + backend + `;return }`,
		`func Entry() p.Entry {var e=p.Entry{Manifest:` + backend + `};return e}`,
		`func Entry() p.Entry {m:=` + backend + `;e:=p.Entry{};e.Manifest=m;return e}`,
	} {
		writeFixture(t, dir, "plugin.go", []byte(header+body))
		err := readPreview(new(installInfo), dir)
		if err == nil || !strings.Contains(err.Error(), "Dependencies.Backend") || !strings.Contains(err.Error(), "plugin.go:") {
			t.Errorf("unresolved backend in %s: %v", body, err)
		}
	}
	writeFixture(t, dir, "plugin.go", []byte(header+`func Entry() p.Entry { cfg:=options{}; cfg.Dependencies=env(); return buildEntry(cfg) }`))
	if err := readPreview(new(installInfo), dir); err != nil {
		t.Fatalf("unrelated assignment: %v", err)
	}
	writeFixture(t, dir, "plugin.go", []byte(header+`
var unused = p.Manifest{Requires:map[string]string{"member":"*"}}
func Entry() p.Entry {
    _ = p.Manifest{Dependencies:p.Dependencies{Backend:versions()}}
    return helper()
}`))
	info := &installInfo{}
	if err := readPreview(info, dir); err != nil || len(info.Requires) != 0 || !info.Dependencies.IsZero() {
		t.Fatalf("used an unrelated manifest: %+v %v", info, err)
	}
}

func TestKnownConstraintsCheckedAlongsideDynamicVersions(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, "operations.go", []byte("package article"))
	writeFixture(t, dir, "plugin.go", []byte(`package article
import p "go.catchadmin.com/catchadmin/plugin"
func Entry() p.Entry {return p.Entry{Manifest:p.Manifest{ID:"article",Version:"1.0.0",
	Requires:map[string]string{"admin":"^2.0.0","other":dynamicVersion()},
}}}`))
	info := &installInfo{githubRelease: githubRelease{Tag: "v1.0.0"}}
	if err := readPreview(info, dir); err != nil || !slices.Equal(info.Requires, []string{"admin", "other"}) || info.Dependencies.Plugins["admin"] != "^2.0.0" {
		t.Fatalf("partial preview: %+v %v", info, err)
	}
	catalog, err := plugin.NewCatalog(
		plugin.Entry{Manifest: plugin.Manifest{ID: "admin", Version: "1.0.0"}},
		plugin.Entry{Manifest: plugin.Manifest{ID: "other", Version: "1.0.0"}},
		plugin.Entry{Manifest: plugin.Manifest{ID: "article", Version: "1.0.0", Requires: map[string]string{"admin": "^1.0.0", "other": "*"}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	preview := &report.Report{DryRun: true}
	info.checkDependencies(catalog, preview)
	if !preview.Failed() || preview.Issues[0].Code != "dependency_conflict" {
		t.Fatalf("missed preview conflict: %+v", preview.Issues)
	}
	r := &report.Report{}
	installer := &Installer{State: lifecycle.New(catalog)}
	if !installer.validRelease(t.Context(), dir, info, r) || info.Dependencies.Plugins["admin"] != "^1.0.0" {
		t.Fatalf("expected compiled requirements: %+v %+v", info, r.Issues)
	}
}

func TestCRUDPreviewKeepsExplicitConstraints(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, "operations.go", []byte("package article"))
	catalog, err := plugin.NewCatalog(plugin.Entry{Manifest: plugin.Manifest{ID: "admin", Version: "1.0.0"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, declaration := range []string{
		`Requires:map[string]string{"admin":"^2.0.0"}`,
		`Dependencies:p.Dependencies{Plugins:map[string]string{"admin":"^2.0.0"}}`,
	} {
		writeFixture(t, dir, "plugin.go", []byte(`package article
import p "go.catchadmin.com/catchadmin/plugin"
func Entry() p.Entry {
    entry:=p.Entry{Manifest:p.Manifest{ID:"article",`+declaration+`}}
    registerResources(&entry)
    registerPost(&entry)
    return entry
}`))
		info := &installInfo{}
		if err := readPreview(info, dir); err != nil {
			t.Fatal(err)
		}
		r := &report.Report{DryRun: true}
		info.checkDependencies(catalog, r)
		if !r.Failed() || r.Issues[0].Code != "dependency_conflict" {
			t.Fatalf("missed conflict for %s: %+v %+v", declaration, info, r.Issues)
		}
	}
}

func TestInstallDefersPluginConstraintsToCatalog(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, "operations.go", []byte("package article"))
	writeFixture(t, dir, "plugin.go", []byte(`package article
import p "go.catchadmin.com/catchadmin/plugin"
func Entry() p.Entry {
	e:=p.Entry{Manifest:p.Manifest{ID:"article", Version:"1.0.0",
		Requires:map[string]string{"admin":" ^1.0.0 "},
		Dependencies:p.Dependencies{Plugins:map[string]string{"admin":"^2.0.0"}},
	}}
	delete(e.Manifest.Dependencies.Plugins,"admin")
	return e
}`))
	info := &installInfo{githubRelease: githubRelease{Tag: "v1.0.0"}}
	if _, err := info.readPackage(dir); err != nil {
		t.Fatal(err)
	}
	catalog, err := plugin.NewCatalog(
		plugin.Entry{Manifest: plugin.Manifest{ID: "admin", Version: "1.0.0"}},
		plugin.Entry{Manifest: plugin.Manifest{ID: "article", Version: "1.0.0", Requires: map[string]string{"admin": " ^1.0.0 "}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	r := &report.Report{}
	installer := &Installer{State: lifecycle.New(catalog)}
	if !installer.validRelease(t.Context(), dir, info, r) || !slices.Equal(info.Requires, []string{"admin"}) {
		t.Fatalf("install: %+v %+v", info, r.Issues)
	}
}
