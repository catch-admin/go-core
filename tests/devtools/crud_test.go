package devtools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCRUDGenerator(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	const command = "catch:make:crud article Post --json"
	c.Command(command).AssertFailed().AssertOutputContains("missing_plugin")
	c.Command("catch:make:plugin article").AssertSuccessful()
	c.Command(command + " --dry-run").AssertSuccessful().AssertOutputContains("plugins/article/web/pages/post/index.vue").
		AssertOutputContains(`"path":"plugins/article/operations.go","action":"update"`)
	dir := filepath.Join(root, "plugins", "article")
	if strings.Contains(generatedText(t, dir, "plugin.go"), "Core:") ||
		!strings.Contains(generatedText(t, dir, "tests/plugin_test.go"), "entry.Manifest.Dependencies.Plugins") {
		t.Fatal("unexpected plugin dependency template")
	}
	if strings.Contains(generatedText(t, dir, "operations.go"), "article.posts") {
		t.Fatal("preview wrote operations")
	}
	if _, err := os.Stat(filepath.Join(dir, "models")); !os.IsNotExist(err) {
		t.Fatalf("preview touched filesystem: %v", err)
	}

	c.Command(command).AssertSuccessful().AssertOutputContains("created").AssertOutputContains("go run . catch:gen:types --plugin=article")
	c.Command("catch:make:crud article Category").AssertSuccessful()
	c.Command(command).AssertSuccessful().AssertOutputMissing(`"created"`).AssertOutputMissing(`"updated"`)
	for path, keys := range map[string][]string{
		"plugin.go":                         {`"go.catchadmin.com/catchadmin/plugin"`, "//go:embed lang/*.json", "Locales:", "Operations: operations()", "registerResources(&entry)", "registerPost(&entry)", "registerCategory(&entry)"},
		"resource_post.go":                  {"entry.Manifest.Menus = append(", "plugin.Menu{"},
		"operations.go":                     {"func operations() []plugin.Operation", `"plugins/article/handlers/requests"`, `"plugins/article/models"`, `"article.posts.index", Query: requests.PostFilters{}, Response: models.Post{}, Page: true`, `"article.posts.show", Response: models.Post{}`, `"article.posts.store", Body: requests.PostForm{}`, `"article.posts.update", Body: requests.PostForm{}`, `"article.posts.destroy"`, `"article.categories.index"`},
		"routes/admin.go":                   {"mountPost(router)", "mountCategory(router)"},
		"database/migrations/migrations.go": {"_create_article_posts", "_create_article_categories"},
		"routes/resource_post.go":           {"middleware.Authenticate{}", "middleware.Permission{}", "article.posts."},
		"handlers/requests/post.go":         {"api.PageParams", "func (f PostFilters) Apply(", `q.WhereContains("title", *f.Title)`, `q.WhereEq("status", *f.Status)`, "validation.Sometimes[int32]", "if f.Status.Present", "return validation.For(f,", "rule.Field(&f.Title, rule.Bail, rule.Required, rule.Max(200))"},
		"handlers/post.go":                  {`"go.catchadmin.com/catchadmin/api"`, "api.Fail(api.PageSizeLimit(maxSize))", "Scope(f.Apply)", "f.Page()", "item.Status = 1"},
		"tests/resource_post_test.go":       {`"go.catchadmin.com/catchadmin"`, `"go.catchadmin.com/catchadmin/tests/testapp"`, `admintest.Create(c, "manager", password)`, `"?title=%25"`, `"?title=_"`, `input["status"] = 1`, `"status": input["status"]`, `AssertJSONPath("data.status", 1)`},
		"web/api/post.ts":                   {"Operations['article.posts.index']['query']", "Operations['article.posts.store']['body']", "Operations['article.posts.update']['body']", "Operations['article.posts.show']['response']['data']", "adminRequest.page<Item>", "adminRequest.post<Item>", "adminRequest.put<Item>"},
		"web/pages/post/index.vue":          {"article.posts.show", "article.posts.store", "article.posts.update", "article.posts.destroy", "data: detail, openEdit: showDetail, close: closeDetail", "showDetail((signal) => show(row.id, signal))", `@closed="closeDetail"`},
	} {
		source, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range keys {
			if strings.Count(string(source), key) != 1 {
				t.Fatalf("%s missing or duplicated %s:\n%s", path, key, source)
			}
		}
	}
	shared := generatedText(t, dir, "resources.go")
	if !strings.Contains(shared, `entry.Manifest.Dependencies.Plugins["admin"] = "^1.0.0"`) || strings.Contains(shared, `entry.Manifest.Requires["admin"] =`) {
		t.Fatalf("new CRUD must default to Dependencies.Plugins: %s", shared)
	}
	test := generatedText(t, dir, "tests/resource_post_test.go")
	_, afterDenied, denied := strings.Cut(test, "client.GetJSON(path).AssertForbidden()")
	_, afterPromotion, promoted := strings.Cut(afterDenied, `"is_super_admin": true`)
	if !denied || !promoted || !strings.Contains(afterPromotion, "admintest.Login(") {
		t.Fatal("expected a forbidden request before promotion and a fresh login afterwards")
	}
	for _, file := range []string{"resource_post.go", "resource_category.go", "resources.go"} {
		if strings.Contains(generatedText(t, dir, file), "Operation") {
			t.Fatalf("unexpected operation declaration in %s", file)
		}
	}
	ops := generatedText(t, dir, "operations.go")
	if strings.Count(ops, "Route:") != 10 {
		t.Fatalf("expected five contracts per resource:\n%s", ops)
	}
	path := filepath.Join(dir, "handlers", "product.go")
	if err := os.WriteFile(path, []byte("package handlers\n"), 0644); err != nil {
		t.Fatal(err)
	}
	c.Command("catch:make:crud article Product --json").AssertFailed().AssertOutputContains("file_conflict")
	if generatedText(t, dir, "operations.go") != ops {
		t.Fatal("mutated operations on conflict")
	}
	if _, err := os.Stat(filepath.Join(dir, "models", "product.go")); !os.IsNotExist(err) {
		t.Fatal("partial write on conflict")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "plugin.go")); err != nil || strings.Contains(string(data), "registerProduct") {
		t.Fatalf("mutated entry on conflict: %v %s", err, data)
	}
	custom := shared + "// custom registration\n"
	if err := os.WriteFile(filepath.Join(dir, "resources.go"), []byte(custom), 0644); err != nil {
		t.Fatal(err)
	}
	c.Command("catch:make:crud article Tag --json").AssertFailed().AssertOutputContains("file_conflict").AssertOutputContains("resources.go")
	if generatedText(t, dir, "resources.go") != custom {
		t.Fatal("overwrote customized resource registration")
	}
}

func TestCRUDRequiresCurrentScaffold(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	c.Command("catch:make:plugin article").AssertSuccessful()
	dir := filepath.Join(root, "plugins/article")
	writeEntry := func(fields string) {
		t.Helper()
		src := `package article
import "go.catchadmin.com/catchadmin/plugin"
func Entry() plugin.Entry {
	entry := plugin.Entry{
		Manifest: plugin.Manifest{ID: "article", Version: "1.0.0"},
		Plugin: plugin.Definition{Operations: operations()` + fields + `},
	}
	return entry
}
`
		if err := os.WriteFile(filepath.Join(dir, "plugin.go"), []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	const cmd = "catch:make:crud article Post --json"
	for _, fields := range []string{"", ", Routes: customRoutes", ", Locales: locales, Routes: customRoutes"} {
		writeEntry(fields)
		before := generatedText(t, dir, "plugin.go")
		c.Command(cmd).AssertFailed().AssertOutputContains("registration_conflict")
		if generatedText(t, dir, "plugin.go") != before {
			t.Fatal("modified unsupported plugin entry")
		}
	}
}

func TestCRUDPreservesManualOperations(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	c.Command("catch:make:plugin article").AssertSuccessful()
	dir := filepath.Join(root, "plugins", "article")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "operations.go"), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	manual := strings.Replace(generatedText(t, dir, "operations.go"), "[]plugin.Operation{}", `[]plugin.Operation{
		// Custom endpoint
		{Route: "article.preview", Summary: "Preview"},
		{Route: "article.products.show"},
	}`, 1)
	write(manual)
	c.Command("catch:make:crud article Product --json").AssertFailed().AssertOutputContains("file_conflict").AssertOutputContains("operations.go")
	if generatedText(t, dir, "operations.go") != manual || strings.Contains(generatedText(t, dir, "plugin.go"), "registerProduct") {
		t.Fatal("modified plugin on route collision")
	}
	if _, err := os.Stat(filepath.Join(dir, "models", "product.go")); !os.IsNotExist(err) {
		t.Fatal("partial write on route collision")
	}

	const cmd = "catch:make:crud article Post --json"
	c.Command(cmd).AssertSuccessful()
	merged := generatedText(t, dir, "operations.go")
	if !strings.Contains(merged, "// Custom endpoint") || strings.Count(merged, `Route: "article.preview", Summary: "Preview"`) != 1 {
		t.Fatalf("lost custom operation or comment:\n%s", merged)
	}
	edited := strings.Replace(merged, `Route: "article.posts.store"`, `Route: "article.posts.store", Summary: "Create"`, 1)
	write(edited)
	c.Command(cmd).AssertFailed().AssertOutputContains("file_conflict").AssertOutputContains("operations.go")
	if generatedText(t, dir, "operations.go") != edited {
		t.Fatal("overwrote manually edited contract")
	}
}

func TestCRUDSpec(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	c.Command("catch:make:plugin article").AssertSuccessful()
	const cmd = "catch:make:crud article Story --spec=story.json --json"
	spec := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "story.json"), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, invalid := range []string{
		`{"fields":[{"name":"deleted_at","type":"text"}]}`,
		`{"fields":[{"name":"title","type":"string"}],"features":{"deletedAt":"true"}}`,
		`{"fields":[{"name":"page","type":"int","search":"eq"}]}`,
		`{"fields":[{"name":"page_params","type":"string","search":"like"}]}`,
		`{"fields":[{"name":"age","type":"int","search":"like"}]}`,
		`{"fields":[{"name":"age","type":"int","ignored":true}]}`,
		`{"fields":[{"name":"age","type":"int","createOnly":true}]}`,
		`{"fields":[{"name":"age","type":"int","createOnly":true,"writable":false},{"name":"title","type":"text"}]}`,
		`{"route":"../posts","fields":[{"name":"title","type":"string"}]}`,
	} {
		spec(invalid)
		c.Command(cmd).AssertFailed().AssertOutputContains("invalid_spec")
	}
	spec(`{"fields":[{"name":"title","type":"string"}],"features":{"softDelete":true}}`)
	c.Command(cmd).AssertFailed().AssertOutputContains("invalid_spec").AssertOutputContains("features.deletedAt")
	spec(`{"name":"Story","title":"动态","table":"article_messages","route":"messages",
        "fields":[{"name":"caption","type":"string","length":80,"required":true},
        {"name":"secret","type":"string","readable":false,"writable":false},
        {"name":"is_public","type":"boolean","search":"eq"}],"features":{"deletedAt":true}}`)
	c.Command(cmd).AssertSuccessful().AssertOutputContains("_create_article_messages.go")
	dir := filepath.Join(root, "plugins", "article")
	check := func(path string, need []string, exclude string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range need {
			if !strings.Contains(string(data), want) {
				t.Fatalf("%s missing %s: %s", path, want, data)
			}
		}
		if exclude != "" && strings.Contains(string(data), exclude) {
			t.Fatalf("unexpected %q in %s", exclude, path)
		}
	}
	check("models/story.go", []string{"DeletedAt", "*time.Time", "Secret", `json:"-"`, `json:"is_public"`}, `json:"secret"`)
	check("tests/resource_story_test.go", []string{`AssertDatabaseMissing("article_messages", db.Values{"id": item.Data.ID})`}, "")
	check("handlers/requests/story.go", []string{"rule.Max(80)", "rule.Required", "validation.Sometimes[bool]", "if f.IsPublic.Present"}, "Secret")
	check("web/api/story.ts", []string{"Operations['article.messages.show']['response']['data']", "/article/messages"}, "secret")
	check("web/pages/story/form.vue", []string{"is_public:", "Required<Input>"}, "secret")

	spec(`{"fields":[{"name":"token","type":"string","readable":false,"createOnly":true,"required":true},
 {"name":"name","type":"string","required":true},{"name":"count","type":"int","writable":false},
 {"name":"note","type":"text","readable":false},{"name":"active","type":"boolean"}]}`)
	c.Command("catch:make:crud article Client --spec=story.json").AssertSuccessful()
	check("operations.go", []string{"Body: requests.StoreClient{}", "Body: requests.UpdateClient{}", `"article.messages.show"`}, "ClientForm")
	check("handlers/requests/client.go", []string{"type StoreClient struct", "type UpdateClient struct", `json:"active,omitzero"`, "f.UpdateClient.Apply(item)", "validation.Sometimes[*string]", "if f.Note.Present"}, "Count")
	check("web/pages/client/form.vue", []string{"hidden: !!item", "required: !item", "name: form.name", "changed.add('note')", "changed.has('note')"}, "token: form.token")
	check("web/api/client.ts", []string{"Operations['article.clients.update']['body']", "token?: never"}, "token: string")
	clientTest := generatedText(t, dir, "tests/resource_client_test.go")
	_, afterEdit, _ := strings.Cut(clientTest, "client.PutJSON(detail, map[string]any{")
	_, assertion, _ := strings.Cut(afterEdit, `AssertDatabaseHas("article_clients", db.Values{`)
	assertion, _, _ = strings.Cut(assertion, "})")
	fields := strings.Join(strings.Fields(assertion), " ")
	if !strings.Contains(fields, `"note": "A"`) || !strings.Contains(fields, `"active": true`) {
		t.Fatalf("expected omitted note and active to be preserved after edit, got %s", fields)
	}

	spec(`{"fields":[{"name":"enabled","type":"int","form":"switch"}]}`)
	c.Command("catch:make:crud article Flag --spec=story.json").AssertSuccessful()
	check("tests/resource_flag_test.go", []string{`"enabled": 2`, `input["enabled"] = 1`, `"enabled": input["enabled"]`}, `input["enabled"] = 2`)

	spec(`{"fields":[{"name":"title","type":"string"}]}`)
	c.Command("catch:make:crud article Note --spec=story.json").AssertSuccessful()
	check("models/note.go", nil, "DeletedAt")
	check("handlers/note.go", []string{"f.Page()"}, "Scope(")
	check("handlers/requests/note.go", []string{"api.PageParams", "validation.Sometimes[*string]", "if f.Title.Present"}, "go.laravel.com/model")
	for table, reserved := range map[string]bool{"article_messages": true, "article_notes": false} {
		files, err := filepath.Glob(filepath.Join(dir, "database", "migrations", "*_create_"+table+".go"))
		if err != nil || len(files) != 1 {
			t.Fatalf("expected one migration for %s, got %v, %v", table, files, err)
		}
		if strings.Contains(generatedText(t, "", files[0]), "t.SoftDeletes()") != reserved {
			t.Errorf("unexpected deleted_at column setting for %s", table)
		}
	}
}
