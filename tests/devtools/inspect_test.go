package devtools_test

import (
	"os"
	"testing"
	"testing/fstest"

	"go.catchadmin.com/catchadmin"
	"go.catchadmin.com/catchadmin/plugin"
	"go.catchadmin.com/catchadmin/tests/devtools/testdata/books"
	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func TestInspectCompiledPlugins(t *testing.T) {
	hello := func(*web.Request) *web.Response { return web.NoContent() }
	c := newClient(t, t.TempDir(),
		plugin.Entry{Manifest: plugin.Manifest{ID: "base", Version: "1.0.0"}},
		plugin.Entry{
			Manifest: plugin.Manifest{
				ID: "news", Version: "2.0.0", Requires: map[string]string{"base": "^1.0"},
				Menus:           []plugin.Menu{{Name: "Posts", Title: "Posts", Path: "/posts", Component: "/posts"}},
				Permissions:     []string{"news.posts.index"},
				PermissionMenus: map[string]string{"news.posts.index": "Posts"},
			},
			Plugin: plugin.Definition{Routes: func(router *routing.Router) {
				router.Get("/posts", hello).Name("news.posts.index")
				router.Get("/posts/{id}", hello).Name("news.posts.show")
			}},
		})
	c.Command("catch:inspect --json").AssertSuccessful().
		AssertOutputContains(`"id":"base"`).AssertOutputContains(`"id":"news"`)
	c.Command("catch:inspect --plugin=news --json").AssertSuccessful().
		AssertOutputContains(`"permission_menus":{"news.posts.index":"Posts"}`).
		AssertOutputContains(`"requires":{"base":"^1.0"}`).AssertOutputMissing(`"id":"base"`)
	c.Command("catch:inspect --route=news.posts.show --json").AssertSuccessful().
		AssertOutputContains(`/posts/{id}"`).AssertOutputContains(`"authenticated":false`).
		AssertOutputMissing("news.posts.index").AssertOutputMissing(`"id":"base"`)
	c.Command("catch:inspect --plugin=base --route=news.posts.show --json").AssertFailed().AssertOutputContains("unknown_route")
	c.Command("catch:inspect --plugin=missing --json").AssertFailed().AssertOutputContains("unknown_plugin")
	for _, flags := range []string{"--related", "--model=Post --related", "--model=Post --table=posts", "--route=news.posts.show --component=Grid"} {
		c.Command("catch:inspect " + flags + " --json").AssertFailed().AssertOutputContains("invalid_filter")
	}
	c.Command("catch:inspect --table=public.posts --json").AssertFailed().AssertOutputContains("invalid_table")
	c.Command("catch:inspect --plugin=missing --model=Post --json").AssertFailed().AssertOutputContains("unknown_plugin")
	c.Command("catch:inspect --route=news.posts.show --related --json").AssertSuccessful().
		AssertOutputContains("handler_source_unavailable").AssertOutputContains(`"basis":"static_candidates"`)
}

func inspectHost(t *testing.T, files map[string]string, entries ...plugin.Entry) *laraveltest.Client {
	t.Helper()
	root := t.TempDir()
	src := fstest.MapFS{}
	for name, data := range files {
		src[name] = &fstest.MapFile{Data: []byte(data)}
	}
	if err := os.CopyFS(root, src); err != nil {
		t.Fatal(err)
	}
	return laraveltest.New(t, laravel.Options{Packages: []laravel.Package{catchadmin.ServiceProvider(entries...)}},
		laraveltest.Env(map[string]string{"APP_BASE_PATH": root, "DATABASE_URL": "", "CATCHADMIN_ROUTE_PREFIX": "/ops"}))
}

func TestInspectModelAndTableWithoutDatabase(t *testing.T) {
	c := inspectHost(t, map[string]string{
		"plugins/news/plugin.go": "package news",
		"plugins/news/models/post.go": `package models
import orm "go.laravel.com/model"
type Post struct {
	orm.Model
	ID int64
	OwnerID int64 ` + "`db:\"author_id,default\" json:\"owner_id\"`" + `
	Author *User ` + "`model:\"belongs_to\"`" + `
	Ignore string ` + "`db:\"-\"`" + `
}
type Category struct{ orm.Model }
type Dynamic struct{ orm.Model }
func (Dynamic) TableName() string { return prefix + "_dynamic" }
type Filters struct{ Title string }`,
		"plugins/news/models/table.go": `package models
func (*Post) TableName() string { return "news_posts" }`,
		"plugins/news/database/migrations/create.go": `package migrations
import s "go.laravel.com/schema"
func up(){ s.Create(ctx,"news_posts",create); s.Alter(ctx,"news_posts",alter) }`,
		"plugins/old/models/post.go": `package models
type Post struct{ ID int64 }
func (Post) TableName() string { return "old_posts" }`,
	}, plugin.Entry{Manifest: plugin.Manifest{ID: "news", Version: "1.0.0"}},
		plugin.Entry{Manifest: plugin.Manifest{ID: "old", Version: "1.0.0"}})
	c.Command("catch:inspect --plugin=news --json").AssertSuccessful().AssertOutputContains("plugins/news/plugin.go")
	c.Command("catch:inspect --model=Post --json").AssertSuccessful().
		AssertOutputContains("news_posts").AssertOutputContains("old_posts").AssertOutputMissing("schema_unavailable")
	c.Command("catch:inspect --plugin=news --model=Post --json").AssertSuccessful().
		AssertOutputContains(`"column":"author_id"`).AssertOutputContains(`"json":"owner_id"`).
		AssertOutputContains(`"relation":"belongs_to"`).AssertOutputMissing("Ignore").AssertOutputMissing("old_posts")
	c.Command("catch:inspect --model=Category --json").AssertSuccessful().
		AssertOutputContains(`"table":"categories"`).AssertOutputContains(`"table_source":"convention"`)
	c.Command("catch:inspect --model=Dynamic --json").AssertSuccessful().
		AssertOutputContains(`"table_source":"dynamic"`).AssertOutputMissing("dynamics")
	c.Command("catch:inspect --model=Filters --json").AssertFailed().AssertOutputContains("unknown_model")
	c.Command("catch:inspect --table=news_posts --json").AssertSuccessful().
		AssertOutputContains("schema_unavailable").AssertOutputContains(`"status":"unavailable"`).
		AssertOutputContains("plugins/news/models/post.go").AssertOutputContains("plugins/news/database/migrations/create.go").
		AssertOutputContains(`"name":"Alter"`).AssertOutputContains(`"columns":[]`).AssertOutputMissing("old_posts")
	c.Command("catch:inspect --plugin=old --table=news_posts --json").AssertFailed().AssertOutputContains("unknown_table")
	c.Command("catch:inspect --table=missing --json").AssertFailed().AssertOutputContains("schema_unavailable")
}

func TestInspectVueComponents(t *testing.T) {
	c := inspectHost(t, map[string]string{
		"web/src/components/table-panel/index.vue": `<script setup>
defineOptions({ name: 'TablePanel' })
defineProps<{ busy: boolean }>()
defineEmits<{ refresh: [] }>()
defineSlots<{ toolbar(): unknown }>()
</script>`,
		"plugins/news/web/pages/editor.vue": `<script setup>
import Panel from '@/components/table-panel/index.vue'
</script>
<template><PanelHeading /><Panel /></template>`,
		"plugins/news/web/pages/list.vue":            `<template><table-panel /></template>`,
		"plugins/news/web/components/Badge.vue":      `<template><span /></template>`,
		"web/src/components/Badge.vue":               `<template><b /></template>`,
		"web/src/node_modules/components/Hidden.vue": `<template />`,
	}, plugin.Entry{Manifest: plugin.Manifest{ID: "news", Version: "1.0.0"}})
	c.Command("catch:inspect --component=TablePanel --json").AssertSuccessful().
		AssertOutputContains("web/src/components/table-panel/index.vue").
		AssertOutputContains(`"name":"defineProps"`).AssertOutputContains(`"name":"defineEmits"`).
		AssertOutputContains(`"name":"defineSlots"`).AssertOutputContains(`"name":"Panel","path":"plugins/news/web/pages/editor.vue","line":4`).
		AssertOutputContains("plugins/news/web/pages/list.vue")
	c.Command("catch:inspect --component=table-panel --json").AssertSuccessful().AssertOutputContains("TablePanel")
	c.Command("catch:inspect --component=Badge --plugin=news --json").AssertSuccessful().
		AssertOutputContains("plugins/news/web/components/Badge.vue").AssertOutputMissing("web/src/components/Badge.vue")
	c.Command("catch:inspect --component=Hidden --json").AssertFailed().AssertOutputContains("unknown_component")
}

func TestInspectRelatedRoute(t *testing.T) {
	entry := plugin.Entry{Manifest: plugin.Manifest{ID: "books", Version: "1.0.0"}, Plugin: plugin.Definition{
		Routes: func(router *routing.Router) {
			router.Get("/books", books.Handler{}.Index).Name("books.index")
			router.Get("/books/{id}", books.Options).Name("books.show")
		},
		Operations: []plugin.Operation{{Route: "books.index", Page: true, Response: books.Book{}}, {Route: "books.show", Response: books.Book{}}},
	}}
	c := inspectHost(t, map[string]string{
		"core/tests/devtools/testdata/books/other/broken.go": "package",
		"core/tests/devtools/testdata/books/handler.go": `package books
import (
	input "plugins/books/handlers/requests"
	m "plugins/books/models"
)
func (Handler) Index(){ f := query[input.Filters](); bookQuery(f) }
func bookQuery(f input.Filters){ model.Query[m.Book]() }
func (Handler) Export(){ bookQuery(nil) }
func (Handler) Other(){ model.Query[m.Author]() }`,
		"plugins/books/models/book.go": `package models
import "go.laravel.com/model"
type Book struct{ model.Model; Title string }
type Author struct{ model.Model }`,
		"plugins/books/handlers/requests/book.go": `package requests
type Filters struct{ Title string }`,
		"plugins/books/web/api.ts": `export const options = () => request.get<Pick<Book, 'id'>[]>({ url: '/books', params: {all:1} })
export const createBook = () => request.post({ url: '/books' })
export const other = () => request.get({ url: '/books/all' })`,
		"plugins/books/web/pages/form.vue": `import { options as choices } from '../api'
const items = choices()`,
		"plugins/books/web/pages/wrong.vue": `import { options } from '../other'
const items = options()`,
		"plugins/orders/tests/checkout_test.go": `package orders
func TestCheckout(t *testing.T){ c.GetJSON("/ops/books?all=1") }
func TestLookup(t *testing.T){ const url = "/ops/books"; c.GetJSON(url+"?size=10") }
func TestUnrelated(t *testing.T){ c.GetJSON("/ops/books/all"); c.PostJSON("/ops/books", nil) }`,
	}, entry, plugin.Entry{Manifest: plugin.Manifest{ID: "orders", Version: "1.0.0"}})
	c.Command("catch:inspect --route=books.index --json").AssertSuccessful().AssertOutputMissing(`"related"`)
	c.Command("catch:inspect --plugin=books --route=books.index --related --json").AssertSuccessful().
		AssertOutputContains("core/tests/devtools/testdata/books/handler.go").AssertOutputMissing("source_parse_failed").
		AssertOutputContains(`"table":"books"`).AssertOutputContains("plugins/books/handlers/requests/book.go").
		AssertOutputContains("bookQuery").AssertOutputContains("Handler.Export").AssertOutputMissing("Author").
		AssertOutputContains("plugins/books/web/pages/form.vue").AssertOutputMissing("wrong.vue").
		AssertOutputContains("TestCheckout").AssertOutputContains("TestLookup").AssertOutputMissing("TestUnrelated").
		AssertOutputMissing("createBook").AssertOutputMissing(`"name":"other"`)
}

func TestInspectGeneratedCRUD(t *testing.T) {
	root := t.TempDir()
	generator := newClient(t, root)
	generator.Command("catch:make:plugin library --json").AssertSuccessful()
	generator.Command("catch:make:crud library Book --json").AssertSuccessful()
	c := newClient(t, root, plugin.Entry{Manifest: plugin.Manifest{ID: "library", Version: "1.0.0"}, Plugin: plugin.Definition{
		Routes: func(router *routing.Router) {
			router.Get("/library/books", books.Handler{}.Index).Name("library.books.index")
			router.Get("/library/books/{id}", books.Options).Name("library.books.show")
			router.Delete("/library/books/{id}", books.Destroy).Name("library.books.destroy")
		},
		Operations: []plugin.Operation{{Route: "library.books.index", Response: books.Book{}}, {Route: "library.books.show", Response: books.Book{}}, {Route: "library.books.destroy"}},
	}})
	c.Command("catch:inspect --model=Book --json").AssertSuccessful().AssertOutputContains(`"table":"library_books"`)
	for route, method := range map[string]string{"index": "list", "show": "show", "destroy": "destroy"} {
		c.Command("catch:inspect --route=library.books." + route + " --related --json").AssertSuccessful().
			AssertOutputContains(`"api":[{"name":"` + method + `","path":"plugins/library/web/api/book.ts"`).
			AssertOutputContains(`"callers":[{"name":"` + method + `","path":"plugins/library/web/pages/book/index.vue"`)
	}
}
