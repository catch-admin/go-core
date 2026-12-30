package inspect

import (
	"os"
	"path/filepath"
	"testing"

	"go.catchadmin.com/catchadmin/internal/devtools/report"
)

func TestPluginHandlerSource(t *testing.T) {
	root := t.TempDir()
	for name, src := range map[string]string{
		"plugins/books/handlers/other/broken.go": "package",
		"plugins/books/handlers/handler.go": `package books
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
	} {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	const symbol = "plugins/books/handlers.Handler.Index"
	src := HandlerIndex{}.Handler(root, symbol)
	if src.Path != "plugins/books/handlers/handler.go" {
		t.Fatalf("source: %+v", src)
	}
	s := Source{FS: os.DirFS(root), Report: &report.Report{}}
	var info relatedInfo
	s.relatedGo(&info, routeInfo{Handler: symbol, Source: src}, []string{"plugins/books"})
	if len(s.Report.Issues) > 0 || len(info.Models) != 1 || info.Models[0].Name != "Book" ||
		len(info.Requests) != 1 || info.Requests[0].Path != "plugins/books/handlers/requests/book.go" ||
		len(info.Helpers) != 1 || info.Helpers[0].Name != "bookQuery" ||
		len(info.Helpers[0].OtherCallers) != 1 || info.Helpers[0].OtherCallers[0].Name != "Handler.Export" {
		t.Fatalf("unexpected related sources: %+v, issues: %+v", info, s.Report.Issues)
	}
}
