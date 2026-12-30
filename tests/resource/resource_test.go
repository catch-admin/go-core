package resource_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.catchadmin.com/catchadmin/access"
	"go.catchadmin.com/catchadmin/resource"
	"go.catchadmin.com/catchadmin/tests/testapp"
	"go.catchadmin.com/catchadmin/tree"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/schema"
	"go.laravel.com/web"
)

func resourceContext(t *testing.T) context.Context {
	t.Helper()
	return testapp.New(t, resourceOptions()).Context()
}

func resourceOptions() laravel.Options {
	return laravel.Options{Migrations: []db.Migration{{
		Name: "create_resource_notices",
		Run: func(ctx context.Context) error {
			if err := schema.Create(ctx, "resource_notices", func(b *schema.Blueprint) {
				b.ID()
				b.String("headline")
				b.String("status").Default("published")
				b.String("secret").Default("private")
				b.JSON("preferences").Nullable()
				b.Binary("payload").Nullable()
				b.Integer("owner").Default(1)
			}); err != nil {
				return err
			}
			return schema.Create(ctx, "resource_links", func(b *schema.Blueprint) {
				b.BigIncrements("link_id")
				b.BigInteger("notice_id")
			})
		},
	}, {
		Name: "create_resource_nodes",
		Run: func(ctx context.Context) error {
			return schema.Create(ctx, "resource_nodes", func(b *schema.Blueprint) {
				b.ID()
				b.BigInteger("parent_id")
			})
		},
	}}}
}

func noticeTable() resource.Table {
	return resource.Table{
		TableName: "resource_notices",
		Fields: map[string]resource.Field{
			"id":     {Read: true, Sort: true, Filter: resource.OneOf},
			"title":  {Column: "headline", Read: true, Write: true, Sort: true, Filter: resource.Contains},
			"status": {Read: true, Write: true, Filter: resource.Equal},
			"secret": {Read: true, Write: true, Sort: true, Filter: resource.Equal},
		},
		Scope: func(_ context.Context, _ resource.Operation, q *db.Query) (*db.Query, error) {
			return q.WhereEq("owner", 1).OrWhere("owner", "=", 2), nil
		},
		Narrow: func(_ context.Context, _ resource.Operation, q *db.Query) (*db.Query, error) {
			return q.WhereEq("status", "published"), nil
		},
		AllowField: func(_ context.Context, _ resource.Operation, name string) bool { return name != "secret" },
	}
}

func notices(t *testing.T) (resource.Table, context.Context) {
	t.Helper()
	ctx := resourceContext(t)
	table := noticeTable()
	if err := db.Table(table.TableName).Insert(ctx,
		db.Values{"id": 11, "headline": "100% guide", "status": "published", "owner": 1},
		db.Values{"id": 12, "headline": "100% guide", "status": "published", "owner": 2},
		db.Values{"id": 13, "headline": "100X guide", "status": "published", "owner": 1},
		db.Values{"id": 14, "headline": "Draft", "status": "draft", "owner": 1},
		db.Values{"id": 15, "headline": "Other", "status": "published", "owner": 3},
	); err != nil {
		t.Fatal(err)
	}
	return table, ctx
}

func TestListDetailAndExportUseTheSameFieldAndRowBounds(t *testing.T) {
	table, ctx := notices(t)
	query := resource.Query{Current: 2, Size: 1, Filters: map[string]any{"title": "100%"}, Sort: "title", Fields: []string{"id", "title"}}
	page, err := table.Paginate(ctx, query)
	if err != nil || page.Total() != 2 || page.CurrentPage() != 2 || page.PerPage() != 1 || !reflect.DeepEqual(page.Items(), []db.Values{{"id": int64(12), "title": "100% guide"}}) {
		t.Fatalf("scoped page: %+v, %v", page, err)
	}
	rows, err := table.Export(ctx, query)
	if err != nil || len(rows) != 2 || rows[0]["id"] != int64(11) || rows[1]["id"] != int64(12) {
		t.Fatalf("export: %v, %v", rows, err)
	}
	row, err := table.Detail(ctx, 13)
	if err != nil || !reflect.DeepEqual(row, db.Values{"id": int64(13), "title": "100X guide", "status": "published"}) {
		t.Fatalf("detail: %v, %v", row, err)
	}
	for _, id := range []int64{14, 15, 16} {
		_, err := table.Detail(ctx, id)
		if web.StatusOf(err) != 404 {
			t.Fatalf("detail %d: %v", id, err)
		}
	}
	for _, bad := range []resource.Query{
		{Fields: []string{"secret"}}, {Fields: []string{"headline"}}, {Sort: "secret"},
		{Sort: "owner"}, {Filters: map[string]any{"secret": "private"}}, {Filters: map[string]any{"id": 11}},
		{Size: 101}, {Current: -1},
	} {
		if _, err := table.Paginate(ctx, bad); err == nil {
			t.Fatalf("accepted invalid query %+v", bad)
		}
	}
	table.Narrow = func(_ context.Context, op resource.Operation, q *db.Query) (*db.Query, error) {
		if op == resource.OpExport {
			return q.WhereEq("owner", 2), nil
		}
		return q, nil
	}
	rows, err = table.Export(ctx, resource.Query{Filters: map[string]any{"id": []int64{11, 12, 15}}})
	if err != nil || len(rows) != 1 || rows[0]["id"] != int64(12) {
		t.Fatalf("export scope: %v, %v", rows, err)
	}
}

func TestBatchUpdateAndDeleteRequireAllRecordsInScope(t *testing.T) {
	table, ctx := notices(t)
	setTitle := db.Values{"title": "Revised"}
	if err := table.Update(ctx, []int64{11, 14}, setTitle); web.StatusOf(err) != 404 {
		t.Fatalf("mixed batch: %v", err)
	}
	row, err := table.Detail(ctx, 11)
	if err != nil || row["title"] != "100% guide" {
		t.Fatalf("partial write: %v, %v", row, err)
	}
	if err := table.Update(ctx, []int64{11}, db.Values{"title": "no", "secret": "leak"}); web.StatusOf(err) != 403 {
		t.Fatalf("forbidden column: %v", err)
	}
	var processed []int64
	table.AfterWrite = func(_ context.Context, _ resource.Operation, ids []int64) error {
		processed = ids
		return nil
	}
	if err := table.Update(ctx, []int64{12, 11, 11}, setTitle); err != nil || !slices.Equal(processed, []int64{11, 12}) {
		t.Fatalf("batch: %v, %v", processed, err)
	}
	for _, other := range []int64{15, 16} {
		if err := table.Delete(ctx, []int64{13, other}); web.StatusOf(err) != 404 {
			t.Fatalf("delete with unavailable ID %d: %v", other, err)
		}
	}
	if err := table.Delete(ctx, []int64{11, 12}); err != nil {
		t.Fatal(err)
	}
	remaining, err := db.Table(table.TableName).OrderBy("id").Pluck[int64](ctx, "id")
	if err != nil || !slices.Equal(remaining, []int64{13, 14, 15}) {
		t.Fatalf("remaining IDs after delete: %v, %v", remaining, err)
	}
}

func TestAfterWriteErrorsPreserveSuccessfulWrites(t *testing.T) {
	table, ctx := notices(t)
	failure := errors.New("relation persistence failed")
	var calls []resource.Operation
	table.AfterWrite = func(hookCtx context.Context, op resource.Operation, ids []int64) error {
		if db.From(hookCtx) != db.From(ctx) {
			t.Errorf("%s hook received a different database connection", op)
		}
		calls = append(calls, op)
		if err := db.Table("resource_links").Insert(hookCtx, db.Values{"notice_id": ids[0]}); err != nil {
			return err
		}
		return failure
	}

	id, err := table.Create(ctx, db.Values{"title": "Created"})
	if id == 0 || !errors.Is(err, failure) {
		t.Fatalf("create returned ID %d, error %v", id, err)
	}
	if err := table.Update(ctx, []int64{id}, db.Values{"title": "Updated"}); !errors.Is(err, failure) {
		t.Fatalf("update: %v", err)
	}
	title, err := db.Table(table.TableName).WhereEq("id", id).Value[string](ctx, "headline")
	if err != nil || title != "Updated" {
		t.Fatalf("saved title: %q, %v", title, err)
	}
	if err := table.Delete(ctx, []int64{11, 12}); !errors.Is(err, failure) {
		t.Fatalf("delete: %v", err)
	}
	exists, err := db.Table(table.TableName).WhereIn("id", []int64{11, 12}).Exists(ctx)
	if err != nil || exists {
		t.Fatalf("deleted rows still present: %t, %v", exists, err)
	}
	if !slices.Equal(calls, []resource.Operation{resource.OpCreate, resource.OpUpdate, resource.OpDelete}) {
		t.Fatalf("hook calls: %v", calls)
	}
	links, err := db.Table("resource_links").OrderBy("link_id").Pluck[int64](ctx, "notice_id")
	if err != nil || !slices.Equal(links, []int64{id, id, 11}) {
		t.Fatalf("saved relations: %v, %v", links, err)
	}
}

func TestScopeViolationsRollBackBeforeAfterWrite(t *testing.T) {
	table, ctx := notices(t)
	table.AfterWrite = func(_ context.Context, op resource.Operation, ids []int64) error {
		t.Errorf("unexpected %s hook for %v", op, ids)
		return nil
	}
	if id, err := table.Create(ctx, db.Values{"title": "Out of scope", "status": "draft"}); id != 0 || web.StatusOf(err) != 403 {
		t.Fatalf("create returned ID %d, error %v", id, err)
	}
	exists, err := db.Table(table.TableName).WhereEq("headline", "Out of scope").Exists(ctx)
	if err != nil || exists {
		t.Fatalf("out-of-scope row persisted: %t, %v", exists, err)
	}
	if err := table.Update(ctx, []int64{11, 12}, db.Values{"status": "draft"}); web.StatusOf(err) != 403 {
		t.Fatalf("out-of-scope update: %v", err)
	}
	for _, id := range []int64{11, 12} {
		if _, err := table.Detail(ctx, id); err != nil {
			t.Fatalf("record %d left its original scope: %v", id, err)
		}
	}
	for _, ids := range [][]int64{{14}, {15}, {13, 15}} {
		if err := table.Delete(ctx, ids); web.StatusOf(err) != 404 {
			t.Fatalf("delete %v: %v", ids, err)
		}
	}
	count, err := db.Table(table.TableName).Count(ctx)
	if err != nil || count != 5 {
		t.Fatalf("rows remaining after rejected deletes: %d, %v", count, err)
	}
}

func TestSingleWritesUseTheConfiguredIntegerKey(t *testing.T) {
	_, ctx := notices(t)
	links := resource.Table{TableName: "resource_links", Key: "link_id", Fields: map[string]resource.Field{
		"notice_id": {Read: true, Write: true},
	}}
	id, err := links.Create(ctx, db.Values{"notice_id": 11})
	if err != nil {
		t.Fatal(err)
	}
	exists, err := db.Table(links.TableName).WhereEq("link_id", id).WhereEq("notice_id", 11).Exists(ctx)
	if err != nil || !exists {
		t.Fatalf("generated key %d: %v, %v", id, exists, err)
	}
	if err := links.Update(ctx, []int64{id, id}, db.Values{"notice_id": 11}); err != nil {
		t.Fatalf("same-value update: %v", err)
	}
	if err := links.Update(ctx, []int64{id}, db.Values{"link_id": 99}); web.StatusOf(err) != 403 {
		t.Fatalf("primary key update: %v", err)
	}
	if err := links.Delete(ctx, []int64{id}); err != nil {
		t.Fatal(err)
	}
	links.AfterWrite = func(_ context.Context, op resource.Operation, ids []int64) error {
		t.Errorf("unexpected %s hook for %v", op, ids)
		return nil
	}
	if err := links.Update(ctx, []int64{id}, db.Values{"notice_id": 12}); web.StatusOf(err) != 404 {
		t.Fatalf("update missing row: %v", err)
	}
	if err := links.Delete(ctx, []int64{id}); web.StatusOf(err) != 404 {
		t.Fatalf("delete missing row: %v", err)
	}
	if id, err := links.Create(ctx, db.Values{"notice_id": nil}); id != 0 || err == nil {
		t.Fatalf("create with null notice_id returned ID %d, error %v", id, err)
	}
}

func TestSubjectScopeRejectsMissingIdentity(t *testing.T) {
	table, ctx := notices(t)
	table.Narrow = resource.ForSubject(func(_ context.Context, subject access.Subject, _ resource.Operation, q *db.Query) (*db.Query, error) {
		return q.WhereEq("owner", subject.ID), nil
	})
	if _, err := table.Paginate(ctx, resource.Query{}); web.StatusOf(err) != 401 {
		t.Fatalf("anonymous row scope: %v", err)
	}
}

func TestTree(t *testing.T) {
	type item struct{ id, parent int }
	id := func(i item) int { return i.id }
	parent := func(i item) int { return i.parent }
	roots, err := tree.Build([]item{{4, 3}, {3, 1}, {2, 1}, {1, 0}}, 0, id, parent)
	if err != nil || len(roots) != 1 || len(roots[0].Children) != 2 || roots[0].Children[0].Value.id != 3 || roots[0].Children[0].Children[0].Value.id != 4 {
		t.Fatalf("tree: %v, %v", roots, err)
	}
	for _, tc := range []struct {
		rows    []item
		problem string
	}{
		{[]item{{1, 0}, {1, 1}}, "duplicate"}, {[]item{{1, 0}, {2, 3}, {3, 2}}, "cycle"},
		{[]item{{1, 1}}, "cycle"}, {[]item{{1, 0}, {2, 99}}, "missing parent"},
	} {
		t.Run(fmt.Sprint(tc.rows), func(t *testing.T) {
			_, err := tree.Build(tc.rows, 0, id, parent)
			if err == nil || !strings.Contains(err.Error(), tc.problem) {
				t.Fatalf("got %v, want %s", err, tc.problem)
			}
		})
	}
}

type treeNode struct {
	ID, ParentID int64
}

func (*treeNode) TableName() string { return "resource_nodes" }

func TestCheckAncestors(t *testing.T) {
	ctx := resourceContext(t)
	if err := db.Table("resource_nodes").Insert(ctx,
		db.Values{"id": 1, "parent_id": 0},
		db.Values{"id": 2, "parent_id": 1},
		db.Values{"id": 3, "parent_id": 2},
		db.Values{"id": 4, "parent_id": 99},
		db.Values{"id": 5, "parent_id": 6},
		db.Values{"id": 6, "parent_id": 5},
	); err != nil {
		t.Fatal(err)
	}

	missing, cycle := errors.New("missing parent"), errors.New("cycle")
	for _, tc := range []struct {
		id, parent int64
		want       error
	}{
		{2, 0, nil},
		{4, 3, nil},
		{0, 4, nil},
		{0, 99, missing},
		{1, 4, missing},
		{1, 1, cycle},
		{1, 3, cycle},
		{1, 5, cycle},
	} {
		if err := tree.CheckAncestors[treeNode](ctx, tc.id, tc.parent, missing, cycle); err != tc.want {
			t.Errorf("CheckAncestors(id=%d, parent=%d) = %v, want %v", tc.id, tc.parent, err, tc.want)
		}
	}
}
