package devtools_test

import (
	"fmt"
	"path/filepath"
	"testing"

	"go.catchadmin.com/catchadmin/plugin"
)

func TestInspectInstalledCoreAPI(t *testing.T) {
	t.Setenv("GOWORK", "off")
	dir, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	const module = "go.catchadmin.com/catchadmin"
	c := inspectHost(t, map[string]string{
		"go.mod": fmt.Sprintf("module app\n\ngo 1.27\nrequire %s v0.0.0\nreplace %s => %q\n", module, module, filepath.ToSlash(dir)),
		"plugins/news/handlers/news.go": `package handlers
import res "go.catchadmin.com/catchadmin/resource"
func get(){ res.Paginate(ctx, q, filters); res.Contains.LikePattern("test") }`,
		"handlers/other.go": `package handlers
import "go.catchadmin.com/catchadmin/resource"
func other(){ resource.Paginate(ctx, q, filters) }`,
		"plugins/news/handlers/unused.go": `package handlers
import "unrelated/resource"
func unused(){ resource.Paginate(ctx, q, filters) }`,
	}, plugin.Entry{Manifest: plugin.Manifest{ID: "news", Version: "1.0.0"}})
	c.Command("catch:inspect --api=core.ServiceProvider --json").AssertSuccessful().
		AssertOutputContains(`"package":"catchadmin"`).AssertOutputContains(`"import_path":"` + module + `"`).
		AssertOutputContains(`"core":"` + plugin.ContractVersion + `"`).AssertOutputMissing(`"module_version"`)
	c.Command("catch:inspect --api=resource.Paginate --json").AssertSuccessful().
		AssertOutputContains(module + "/resource").AssertOutputContains(`"usage_count":2`).
		AssertOutputContains("func Paginate[T any]").AssertOutputContains("(*pagination.Paginator[T], error)").
		AssertOutputContains("docs/05-model-lists.md").AssertOutputContains("plugins/news/handlers/news.go").
		AssertOutputMissing("unused.go").AssertOutputMissing("modelListQuery").AssertOutputMissing(dir)
	c.Command("catch:inspect --api=resource.Paginate --plugin=news --json").AssertSuccessful().
		AssertOutputContains(`"usage_count":1`).AssertOutputMissing("handlers/other.go")
	c.Command("catch:inspect --api=resource.Table.Detail --json").AssertSuccessful().
		AssertOutputContains("func (t Table) Detail(").AssertOutputMissing("Table.Update")
	c.Command("catch:inspect --api=resource.Match.LikePattern --json").AssertSuccessful().
		AssertOutputContains("plugins/news/handlers/news.go").AssertOutputContains(`"usage_count":1`)
	c.Command("catch:inspect --api=resource.Contains --json").AssertSuccessful().
		AssertOutputContains("const Contains Match").AssertOutputMissing("const Equal")
	c.Command("catch:inspect --api=access --json").AssertSuccessful().
		AssertOutputContains("access.Current(r)").AssertOutputContains(`"name":"Subject.AuthIdentifier"`)
	c.Command("catch:inspect --api=resource.NotExported --json").AssertFailed().AssertOutputContains("unknown_api")
	c.Command("catch:inspect --api=excel --model=Book --json").AssertFailed().AssertOutputContains("invalid_filter")
	for _, name := range []string{"internal", "../plugins", "resource.modelListQuery", "-json", "tests"} {
		c.Command("catch:inspect --api=" + name + " --json").AssertFailed().AssertOutputContains("invalid_api")
	}
}
