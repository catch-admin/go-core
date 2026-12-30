package project

import (
	"maps"
	"testing"
	"testing/fstest"
)

func TestPluginFrontendReportsOnlyPublicVersions(t *testing.T) {
	files := fstest.MapFS{
		"web/package.yaml":  {Data: []byte("legacy")},
		"web/package.json5": {Data: []byte("{}")},
	}
	if _, ok, err := PluginFrontend(files); err != nil || ok {
		t.Fatalf("unexpected package: %v %v", ok, err)
	}
	files["web/package.json"] = &fstest.MapFile{Data: []byte(`{
        "dependencies":{"ui":"^1.0.0","lib":"workspace:*","private":"file:../dir","repo":"https://example.org/pkg"},
        "devDependencies":{"tool":"7.0.0"}
    }`)}
	got, ok, err := PluginFrontend(files)
	if err != nil || !ok || !maps.Equal(got, map[string]string{"ui": "^1.0.0", "lib": "workspace:*"}) {
		t.Fatalf("frontend: %v %v %v", got, ok, err)
	}
}
