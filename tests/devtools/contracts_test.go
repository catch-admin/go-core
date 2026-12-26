package devtools_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"go.catchadmin.com/catchadmin"
	"go.catchadmin.com/catchadmin/plugin"
	"go.catchadmin.com/catchadmin/tests/devtools/testdata/books"
	"go.catchadmin.com/catchadmin/tree"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

func contractsPlugin() plugin.Entry {
	type query struct {
		All int `json:"all"`
	}
	type preferences struct {
		Compact bool `json:"compact" request:"optional"`
	}
	type input struct {
		Prefs *preferences                  `json:"prefs,omitempty"`
		Title string                        `json:"title"`
		Code  validation.Sometimes[int]     `json:"code"`
		Note  validation.Sometimes[*string] `json:"note"`
		Owner *int64                        `json:"owner"`
	}
	type item struct {
		Prefs   preferences              `json:"prefs"`
		ID      int64                    `json:"id"`
		Created *time.Time               `json:"created_at"`
		Deleted *time.Time               `json:"deleted_at"`
		Secret  string                   `json:"-"`
		Payload db.JSON[json.RawMessage] `json:"payload"`
		Cover   []byte                   `json:"cover"`
	}
	return plugin.Entry{
		Manifest: plugin.Manifest{ID: "books", Version: "1.0.0"},
		Plugin: plugin.Definition{
			Routes: func(router *routing.Router) {
				show := func(*web.Request) *web.Response { return web.NoContent() }
				router.Get("/books", show).Name("books.index")
				router.Put("/books/{id}", show).Name("books.update")
				router.Get("/books/cover", show).Name("books.cover")
			},
			Operations: []plugin.Operation{
				{Route: "books.index", Name: "BookOptions", When: "all=1", Query: query{}, Response: []int64{}},
				{Route: "books.index", Name: "BookList", Query: &query{}, Response: item{Secret: "do-not-print"}, Page: true},
				{Route: "books.update", Body: input{}, Response: item{}},
			},
		},
	}
}

func TestRuntimeOpenAPI(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root, contractsPlugin())
	runtime := catchadmin.From(c.Context())
	doc, err := runtime.OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	const path = "docs/api/openapi.json"
	if _, err := os.Stat(filepath.Join(root, path)); !os.IsNotExist(err) {
		t.Fatalf("unexpected runtime file: %v", err)
	}
	c.Command("catch:gen:api --json").AssertSuccessful().AssertOutputContains("unknown_operation")
	want := generatedText(t, root, path)
	if string(doc) != want || !strings.Contains(want, `"/admin/books/{id}"`) {
		t.Fatal("runtime contract differs from the full export")
	}
	doc[0] = 0
	if again, err := runtime.OpenAPI(); err != nil || string(again) != want {
		t.Fatalf("caller changed the cached document: %v", err)
	}
}

func TestOperationDescriptions(t *testing.T) {
	type Fields struct {
		Name   string `json:"name" description:"书名"`
		Author string `json:"author" description:"作者"`
	}
	type form struct {
		Fields
		Parent *int64 `json:"parent,omitempty" description:"上级编号"`
	}
	entry := contractsPlugin()
	entry.Plugin.Operations[0].Description = "按条件查询图书"
	entry.Plugin.Operations[2].Body = form{}
	type category struct {
		Children []category `json:"children"`
	}
	type result struct {
		Book     Fields   `json:"book" description:"图书信息"`
		Category category `json:"category" description:"分类树"`
	}
	entry.Plugin.Operations[2].Response = result{}
	root := t.TempDir()
	client := newClient(t, root, entry)
	client.Command("catch:gen:api --json").AssertSuccessful()
	doc, err := openapi3.NewLoader().LoadFromFile(filepath.Join(root, "docs/api/openapi.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Validate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if doc.Paths.Value("/admin/books").Get.Description != "按条件查询图书" {
		t.Fatal("missing shared operation description")
	}
	op := doc.Paths.Value("/admin/books/{id}").Put
	fields := op.RequestBody.Value.Content["application/json"].Schema.Value.Properties
	if fields["name"].Value.Description != "书名" || fields["author"].Value.Description != "作者" ||
		fields["parent"].Value.Description != "上级编号" || len(fields["parent"].Value.AnyOf) != 2 {
		t.Fatal("unexpected request field descriptions")
	}
	data := op.Responses.Value("200").Value.Content["application/json"].Schema.Value.AnyOf[0].Value.Properties["data"].Value.Properties
	if data["book"].Value.Description != "图书信息" || data["book"].Value.Properties["author"].Value.Description != "作者" ||
		data["category"].Ref == "" || data["category"].Value.Description != "分类树" {
		t.Fatal("unexpected response field descriptions")
	}
}

func TestRuntimeOpenAPIInProduction(t *testing.T) {
	entry := contractsPlugin()
	register := entry.Plugin.Routes
	var calls atomic.Int32
	entry.Plugin.Routes = func(router *routing.Router) {
		calls.Add(1)
		register(router)
	}
	c := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{catchadmin.ServiceProvider(entry)}},
		laraveltest.Env(map[string]string{
			"APP_ENV": "production", "APP_DEBUG": "false", "APP_URL": "https://example.test",
			"APP_BASE_PATH": t.TempDir(), "DATABASE_URL": "", "CATCHADMIN_ROUTE_PREFIX": "/office",
		}))
	runtime := catchadmin.From(c.Context())
	before := calls.Load()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			doc, err := runtime.OpenAPI()
			if err != nil || !strings.Contains(string(doc), `"/office/books"`) {
				t.Errorf("missing production route: %v", err)
			}
		})
	}
	wg.Wait()
	if builds := calls.Load() - before; builds != 1 {
		t.Fatalf("built the contract %d times, want 1", builds)
	}
}

func TestGenerateAPIAndTypes(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root, contractsPlugin(), plugin.Entry{Manifest: plugin.Manifest{ID: "archive", Version: "1.0.0"}})
	files := map[string]string{
		"api":   "docs/api/books.json",
		"types": "plugins/books/web/types/api.generated.ts",
	}
	output := map[string]string{}
	for kind, path := range files {
		command := "catch:gen:" + kind + " --plugin=books --json"
		c.Command(command + " --dry-run").AssertSuccessful().AssertOutputContains(path).
			AssertOutputContains(`"routes":3`).AssertOutputContains(`"declared_routes":2`).
			AssertOutputMissing("inferred_routes").AssertOutputContains(`"route":"books.cover"`).
			AssertOutputContains(`"command":"catch:gen:` + kind + `"`)
		full := filepath.Join(root, path)
		if _, err := os.Stat(full); !os.IsNotExist(err) {
			t.Fatalf("preview wrote %s", path)
		}
		c.Command(command).AssertSuccessful().AssertOutputContains("created")
		c.Command(command).AssertSuccessful().AssertOutputContains("unchanged")
		data, err := os.ReadFile(full)
		if err != nil {
			t.Fatal(err)
		}
		output[kind] = string(data)
		for _, private := range []string{"deleted_at", "do-not-print", "Secret", "Present"} {
			if strings.Contains(output[kind], private) {
				t.Fatalf("%s exposed %s", path, private)
			}
		}
	}
	var doc struct {
		OpenAPI string
		Info    struct{ Version string }
		Paths   map[string]map[string]json.RawMessage
	}
	if err := json.Unmarshal([]byte(output["api"]), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.OpenAPI != "3.1.0" || doc.Info.Version != plugin.ContractVersion || len(doc.Paths) != 3 {
		t.Fatalf("unexpected document: %s", output["api"])
	}
	cover := string(doc.Paths["/admin/books/cover"]["get"])
	if !strings.Contains(cover, "Response type not declared") || strings.Contains(cover, `"content"`) {
		t.Fatalf("unexpected response for undeclared route: %s", cover)
	}
	list := string(doc.Paths["/admin/books"]["get"])
	for _, part := range []string{"books.index", "x-catchadmin-handler", "all=1", "current", "size", "total", "date-time", "422"} {
		if !strings.Contains(list, part) {
			t.Fatalf("missing %s in %s", part, list)
		}
	}
	update := string(doc.Paths["/admin/books/{id}"]["put"])
	for _, part := range []string{"requestBody", "path", "id", "title"} {
		if !strings.Contains(update, part) {
			t.Fatalf("missing %s in %s", part, update)
		}
	}
	for _, part := range []string{
		"compact?: boolean", "compact: boolean",
		"BookOptionsQuery", "all: 1", "BookListQuery", "all?: number", "current?: number", "size?: number",
		"BookListResponse", "data: Array<", "payload: unknown", "cover: string", "created_at: string | null", "id: number",
		"BooksUpdateBody", "code?: number", "note?: string | null", "owner: number | null", "title: string", `"books.cover": unknown`,
	} {
		if !strings.Contains(output["types"], part) {
			t.Fatalf("missing %s in %s", part, output["types"])
		}
	}
}

func TestUndeclaredOperation(t *testing.T) {
	c := newClient(t, t.TempDir(), contractsPlugin())
	for _, command := range []string{"catch:inspect --route=books.cover", "catch:check"} {
		c.Command(command + " --json").AssertSuccessful().
			AssertOutputContains(`"code":"unknown_operation"`).AssertOutputContains(`"reason":"missing_declaration"`).
			AssertOutputContains(`"route":"books.cover"`).AssertOutputMissing(`"operations"`)
	}
	c.Command("catch:inspect --route=books.update --json").AssertSuccessful().
		AssertOutputContains(`"operations"`).AssertOutputMissing("unknown_operation")
}

func TestDeclaredTreeComponent(t *testing.T) {
	entry := contractsPlugin()
	entry.Plugin.Operations = append(entry.Plugin.Operations, plugin.Operation{
		Route: "books.cover", Response: []*tree.Node[books.Book]{},
	})
	root := t.TempDir()
	c := newClient(t, root, entry)
	c.Command("catch:gen:api --json").AssertSuccessful().AssertOutputMissing("unknown_operation")
	c.Command("catch:gen:types --json").AssertSuccessful().AssertOutputMissing("unknown_operation")
	const node = "CoreTreeNodeCoreTestsDevtoolsTestdataBooksBook"
	doc := generatedText(t, root, "docs/api/openapi.json")
	if strings.Count(doc, "#/components/schemas/"+node) != 2 {
		t.Error("expected a shared OpenAPI schema for tree roots and children")
	}
	types := generatedText(t, root, "plugins/books/web/types/api.generated.ts")
	if !strings.Contains(types, "export type "+node+" = ") || !strings.Contains(types, "children: Array<"+node+" | null>") {
		t.Error("expected a named recursive TypeScript component")
	}
}

func TestOperationVariants(t *testing.T) {
	type text struct {
		Title string `json:"title" request:"optional,nullable"`
	}
	type linkQuery struct {
		TTL string `json:"ttl"`
	}
	entry := contractsPlugin()
	entry.Plugin.Operations = []plugin.Operation{
		{Route: "books.update", Name: "UpdateDraft", When: "id=draft", Body: text{}, Response: text{}},
		{Route: "books.update", Name: "UpdateCover", When: "id=cover", Body: []byte{}},
		{Route: "books.cover", Download: "*/*"},
		{Route: "books.cover", Name: "CoverLink", When: "ttl", Query: linkQuery{}, Response: ""},
	}
	root := t.TempDir()
	c := newClient(t, root, entry)
	c.Command("catch:gen:api --plugin=books --json").AssertSuccessful()
	c.Command("catch:gen:types --plugin=books --json").AssertSuccessful()
	doc := generatedText(t, root, "docs/api/books.json")
	if !strings.Contains(doc, `"enum"`) || strings.Count(doc, `"id=draft"`) != 2 || !strings.Contains(doc, `"ttl"`) {
		t.Error("missing path choices or branch conditions on input and output")
	}
	types := generatedText(t, root, "plugins/books/web/types/api.generated.ts")
	for _, part := range []string{`id: "draft"`, `id: "cover"`, "title?: string | null", "title: string", "ttl: string"} {
		if !strings.Contains(types, part) {
			t.Errorf("missing %s", part)
		}
	}
}

func TestDeclaredDownload(t *testing.T) {
	entry := contractsPlugin()
	entry.Plugin.Operations = append(entry.Plugin.Operations, plugin.Operation{Route: "books.cover", Download: "image/png"})
	root := t.TempDir()
	c := newClient(t, root, entry)
	c.Command("catch:gen:api --plugin=books --json").AssertSuccessful()
	c.Command("catch:gen:types --json").AssertSuccessful()
	doc := generatedText(t, root, "docs/api/books.json")
	if !strings.Contains(doc, "image/png") || !strings.Contains(doc, "binary") {
		t.Error("missing binary image response")
	}
	types := generatedText(t, root, "plugins/books/web/types/api.generated.ts")
	if !strings.Contains(types, "BooksCoverResponse") || !strings.Contains(types, "Blob") {
		t.Error("expected a Blob for the cover")
	}
}

func TestContractGenerationRejectsStaleDeclarations(t *testing.T) {
	entry := contractsPlugin()
	entry.Plugin.Operations = append(entry.Plugin.Operations, plugin.Operation{Route: "books.missing"})
	root := t.TempDir()
	c := newClient(t, root, entry)
	for _, cmd := range []string{"catch:gen:api", "catch:gen:types", "catch:check"} {
		c.Command(cmd + " --json").AssertFailed().AssertOutputContains("unknown_operation_route")
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatalf("unexpected changes: %v %v", files, err)
	}
}

func TestCheckOperationDeclarations(t *testing.T) {
	for _, tc := range []struct {
		code string
		op   plugin.Operation
	}{
		{"duplicate_operation", plugin.Operation{Route: "books.index", When: "all=1", Name: "Extra"}},
		{"invalid_type_name", plugin.Operation{Route: "books.cover", Name: "BookList"}},
		{"invalid_type_name", plugin.Operation{Route: "books.cover", Name: "not-a-type"}},
		{"invalid_operation_query", plugin.Operation{Route: "books.cover", Query: "title"}},
		{"invalid_operation_schema", plugin.Operation{Route: "books.cover", Page: true}},
		{"invalid_operation_schema", plugin.Operation{Route: "books.cover", Body: make(chan int)}},
		{"invalid_operation_download", plugin.Operation{Route: "books.cover", Download: "png"}},
		{"invalid_operation_download", plugin.Operation{Route: "books.cover", Download: "image/png", Response: "url"}},
		{"invalid_operation_download", plugin.Operation{Route: "books.cover", Download: "image/png", Page: true}},
	} {
		t.Run(tc.code, func(t *testing.T) {
			entry := contractsPlugin()
			entry.Plugin.Operations = append(entry.Plugin.Operations, tc.op)
			c := newClient(t, t.TempDir(), entry)
			for _, cmd := range []string{"catch:check", "catch:gen:types", "catch:gen:api"} {
				c.Command(cmd + " --json").AssertFailed().AssertOutputContains(tc.code)
			}
		})
	}
}

func TestOpenAPIReferencesAndInput(t *testing.T) {
	type branch struct {
		ID       int64                   `json:"id,string"`
		Children []*branch               `json:"children"`
		Labels   db.JSON[map[string]any] `json:"labels"`
	}
	type upload struct {
		File    *web.Upload                   `json:"file"`
		Caption validation.Sometimes[*string] `json:"caption"`
	}
	entry := contractsPlugin()
	entry.Plugin.Operations = []plugin.Operation{
		{Route: "books.index", Response: (*branch)(nil)},
		{Route: "books.update", Body: upload{}},
		{Route: "books.cover", Download: "image/png"},
	}
	root := t.TempDir()
	c := newClient(t, root, entry)
	c.Command("catch:gen:api --json").AssertSuccessful()
	doc, err := openapi3.NewLoader().LoadFromFile(filepath.Join(root, "docs/api/openapi.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Validate(t.Context()); err != nil {
		t.Fatal(err)
	}
	ref := doc.Components.Parameters["AcceptLanguage"]
	if ref == nil || ref.Value.Required || ref.Value.Description == "" {
		t.Fatal("expected a documented, optional Accept-Language header")
	}
	for _, locale := range []string{"zh-CN", "en"} {
		if example := ref.Value.Examples[locale]; example == nil || example.Value.Value != locale {
			t.Fatalf("missing %s language example", locale)
		}
	}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if op.Parameters.GetByInAndName("header", "Accept-Language") != ref.Value {
				t.Fatalf("%s %s: missing shared Accept-Language header", method, path)
			}
		}
	}
	list := doc.Paths.Value("/admin/books").Get
	data := list.Responses.Status(200).Value.Content["application/json"].Schema.Value.AnyOf[0].Value.Properties["data"].Value
	if len(data.AnyOf) != 2 || !data.AnyOf[1].Value.Type.Is("null") {
		t.Fatal("typed nil response lost nullability")
	}
	node := data.AnyOf[0]
	fields := node.Value.Properties
	child := fields["children"].Value.Items.Value
	if node.Ref == "" || len(child.AnyOf) != 2 || child.AnyOf[0].Ref != node.Ref || !child.AnyOf[1].Value.Type.Is("null") {
		t.Fatal("tree children must reference the nullable node type")
	}
	if !fields["id"].Value.Type.Is("string") || fields["labels"].Value.AdditionalProperties.Schema == nil {
		t.Fatal("expected a string ID and an open JSON object")
	}
	body := doc.Paths.Value("/admin/books/{id}").Put.RequestBody.Value
	shape := body.Content["multipart/form-data"].Schema.Value
	if !body.Required || !slices.Equal(shape.Required, []string{"file"}) || shape.Properties["file"].Value.Format != "binary" {
		t.Fatal("expected a required file and optional caption")
	}
	caption := shape.Properties["caption"].Value
	if len(caption.AnyOf) != 2 || !caption.AnyOf[0].Value.Type.Is("string") || !caption.AnyOf[1].Value.Type.Is("null") {
		t.Fatal("caption must accept string or null")
	}
}

func TestInvalidOpenAPIDoesNotWrite(t *testing.T) {
	root := t.TempDir()
	entry := contractsPlugin()
	entry.Plugin.Routes = func(router *routing.Router) {
		show := func(*web.Request) *web.Response { return web.NoContent() }
		router.Get("/books/{slug}", show).Name("books.index")
		router.Put("/books/{id}", show).Name("books.update")
	}
	c := newClient(t, root, entry)
	if doc, err := catchadmin.From(c.Context()).OpenAPI(); doc != nil || err == nil || !strings.Contains(err.Error(), "invalid_openapi") {
		t.Fatalf("expected invalid_openapi with no runtime document, got %d bytes and %v", len(doc), err)
	}
	for _, flags := range []string{" --dry-run", ""} {
		c.Command("catch:gen:api --json" + flags).AssertFailed().AssertOutputContains("invalid_openapi")
	}
	if _, err := os.Stat(filepath.Join(root, "docs/api/openapi.json")); !os.IsNotExist(err) {
		t.Fatalf("invalid document written: %v", err)
	}
}

func generatedText(t *testing.T, root, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
