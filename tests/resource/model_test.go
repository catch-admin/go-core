package resource_test

import (
	"encoding/json/v2"
	"math"
	"net/http"
	"testing"

	"go.catchadmin.com/catchadmin/resource"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

type listNotice struct {
	ID     int64  `json:"id"`
	Title  string `json:"caption" db:"headline"`
	Secret string `json:"-"`
	Owner  int64  `json:"-"`
}

func (*listNotice) TableName() string { return "resource_notices" }

func (listNotice) ListFields() map[string]resource.ListField {
	return map[string]resource.ListField{
		"search": {Column: "headline", Filter: resource.Contains},
		"id":     {Sort: true},
	}
}

func TestPaginateAppliesModelScopeAndDeclaredQueryFields(t *testing.T) {
	_, ctx := notices(t)
	q := model.Query[listNotice]().Scope(func(q *model.Builder[listNotice]) *model.Builder[listNotice] {
		return q.WhereEq("owner", 1)
	}).OrWhereEq("owner", 3).OrderBy("id")
	input := resource.Query{
		Current: 2, Size: 1, Sort: "id", Desc: true, Filters: map[string]any{"search": "100"},
	}
	page, err := resource.Paginate(ctx, q, input)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total() != 2 || page.CurrentPage() != 2 || page.PerPage() != 1 || len(page.Items()) != 1 {
		t.Fatalf("scoped page: %+v", page)
	}
	notice := page.Items()[0]
	if notice.ID != 11 || notice.Title != "100% guide" || notice.Secret != "private" {
		t.Fatalf("scoped notice: %+v", notice)
	}
	data, err := json.Marshal(notice)
	if err != nil || string(data) != `{"id":11,"caption":"100% guide"}` {
		t.Fatalf("public notice: %s, %v", data, err)
	}
	input.Current = 3
	page, err = resource.Paginate(ctx, q, input)
	if err != nil || page.Total() != 2 || page.CurrentPage() != 3 || page.Items() == nil || len(page.Items()) != 0 {
		t.Fatalf("empty page: %+v, %v", page, err)
	}
	for _, input := range []resource.Query{
		{Current: math.MaxInt, Size: 2},
		{Fields: []string{"id"}},
		{Sort: "search"},
		{Filters: map[string]any{"id": 11}},
	} {
		if _, err := resource.Paginate(ctx, q, input); web.StatusOf(err) != http.StatusUnprocessableEntity {
			t.Fatalf("query %+v: got %v, want 422", input, err)
		}
	}
}

func TestPaginateContainsMatchesLiteralText(t *testing.T) {
	ctx := resourceContext(t)
	if err := db.Table("resource_notices").Insert(ctx,
		db.Values{"id": 1, "headline": `Ops_100%\Draft`},
		db.Values{"id": 2, "headline": `OpsX1000Draft`},
	); err != nil {
		t.Fatal(err)
	}
	for _, keyword := range []string{"ops_", "100%", `\Draft`} {
		page, err := resource.Paginate(ctx, model.Query[listNotice](), resource.Query{
			Filters: map[string]any{"search": keyword},
		})
		if err != nil {
			t.Fatal(err)
		}
		if page.Total() != 1 || len(page.Items()) != 1 || page.Items()[0].ID != 1 {
			t.Fatalf("search %q: got %+v, want only ID 1", keyword, page.Items())
		}
	}
}

type LinkKey struct {
	ID int64 `json:"link" db:"link_id"`
}

type resourceLink struct {
	LinkKey
	NoticeID int64       `json:"notice_id"`
	Notice   *listNotice `json:"notice,omitzero" model:"belongs_to"`
}

func TestPaginatePreservesModelOrderingAndEagerLoads(t *testing.T) {
	_, ctx := notices(t)
	if err := db.Table("resource_links").Insert(ctx,
		db.Values{"link_id": 30, "notice_id": 11},
		db.Values{"link_id": 20, "notice_id": 12},
		db.Values{"link_id": 10, "notice_id": 11},
	); err != nil {
		t.Fatal(err)
	}
	q := model.Query[resourceLink]().With("notice").OrderByDesc("notice_id")
	page, err := resource.Paginate(ctx, q, resource.Query{})
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []int64{20, 10, 30}
	if page.CurrentPage() != 1 || page.PerPage() != 20 || page.Total() != 3 || len(page.Items()) != len(wantIDs) {
		t.Fatalf("links page: %+v", page)
	}
	for i, link := range page.Items() {
		if link.ID != wantIDs[i] || link.Notice == nil || link.Notice.ID != link.NoticeID {
			t.Fatalf("link at index %d: %+v, want ID %d and its notice", i, link, wantIDs[i])
		}
	}
}
