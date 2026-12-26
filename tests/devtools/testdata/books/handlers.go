package books

import (
	"time"

	reply "go.catchadmin.com/catchadmin/api"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

type Filters struct {
	Title string `json:"title"`
}

type Book struct {
	model.Model
	ID        int64      `json:"id"`
	Title     string     `json:"title"`
	Published *time.Time `json:"published,omitempty"`
	Secret    string     `json:"-"`
	DeletedAt *time.Time `json:"deleted_at"`
}

type Handler struct{}

func (Handler) Index(r *web.Request) *web.Response {
	f, err := r.Query[Filters]()
	if err != nil {
		return reply.Fail(err)
	}
	query := model.Query[Book]().WhereEq("title", f.Title)
	return reply.Page(query.Paginate(db.Writer(r), r.Page(20)))
}

func Destroy(*web.Request) *web.Response {
	return reply.OK(nil)
}

func Options(*web.Request) *web.Response {
	return reply.OK(Book{})
}
