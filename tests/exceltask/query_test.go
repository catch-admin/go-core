package exceltask_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/routing"
	"go.laravel.com/schema"

	"go.catchadmin.com/catchadmin/access"
	"go.catchadmin.com/catchadmin/exceltask"
	"go.catchadmin.com/catchadmin/plugin"
)

type position struct {
	ID    int64
	Owner string
	Name  string
	Sort  int
}

func (*position) TableName() string { return "export_positions" }

type positionSheet struct{}

func (positionSheet) Name() string { return "positions" }

func (positionSheet) Query(ctx context.Context, f filters) (*model.Builder[position], error) {
	if f.Name == "" {
		return nil, errors.New("missing filter")
	}
	return model.Query[position]().WhereEq("owner", access.Current(ctx).ID).
		WhereEq("name", f.Name).OrderByDesc("sort"), nil
}

func (positionSheet) Map(p position) row {
	return row{Name: p.Name + "-" + strconv.Itoa(p.Sort)}
}

func TestQueryExportInRequestAndWorker(t *testing.T) {
	s := new(store)
	type otherSheet struct{ positionSheet }
	var sheet exceltask.QuerySheet[filters, position, row] = positionSheet{}
	var other exceltask.QuerySheet[filters, position, row] = otherSheet{}
	export := exceltask.FromQuery(sheet)
	entry := plugin.Entry{
		Manifest: plugin.Manifest{ID: "people", Version: "1.0.0"},
		Plugin: plugin.Definition{
			ExcelTaskStore: s,
			ExcelTasks: map[string]exceltask.Handler{
				"positions.export": exceltask.ForExport(exceltask.FromQuery(positionSheet{})),
				"positions.other":  exceltask.ForExport(exceltask.FromQuery(other)),
			},
			Routes: func(router *routing.Router) {
				router.Post("/download", exceltask.Runner{}.ExportHandler(export)).Name("positions.download")
				router.Post("/export", exceltask.Async().ExportHandler(export)).Name("positions.export")
				router.Post("/other", exceltask.Async().ExportHandler(export)).Name("positions.other")
			},
		},
	}
	client := taskClient(t, entry, db.Migration{
		Name: "create_export_positions",
		Run: func(ctx context.Context) error {
			return schema.Create(ctx, "export_positions", func(b *schema.Blueprint) {
				b.ID()
				b.String("owner")
				b.String("name")
				b.Integer("sort")
			})
		},
	})
	ctx := client.Context()
	data := []db.Values{
		{"owner": "52", "name": "HR", "sort": 1},
		{"owner": "53", "name": "IT", "sort": 2},
	}
	for i := range 1001 {
		data = append(data, db.Values{"owner": "52", "name": "IT", "sort": i})
	}
	if err := db.Table("export_positions").Insert(ctx, data...); err != nil {
		t.Fatal(err)
	}

	client.PostJSON("/admin/export", filters{Name: strings.Repeat("a", 129)}).
		AssertUnprocessable().AssertJSONPath("msg", "岗位名称过长")
	if s.req.Action != "" {
		t.Fatal("invalid filters created a task")
	}
	client.PostJSON("/admin/other", filters{Name: "IT"}).AssertServerError()
	if s.req.Action != "" {
		t.Fatal("a different sheet with the same name and types was accepted")
	}
	client.PostJSON("/admin/download", filters{}).AssertServerError()
	res := client.PostJSON("/admin/download", filters{Name: "HR"}).AssertOK().AssertDownload("positions.xlsx")
	if got := rows(t, strings.NewReader(res.Body)); len(got) != 2 || got[0][0] != "岗位名称" || got[1][0] != "HR-1" {
		t.Fatalf("sync rows: %v", got)
	}

	client.PostJSON("/admin/export?name=HR", filters{Name: "IT"}).AssertOK().AssertJSONPath("data.task_id", 41)
	if err := db.Table("export_positions").Insert(ctx, db.Values{"owner": "52", "name": "IT", "sort": 1001}); err != nil {
		t.Fatal(err)
	}
	result := processNext(t, client)
	if result.Outcome != queue.Succeeded || s.result.Succeeded != 1002 || !slices.Equal(s.totals, []int{1000, 1002}) {
		t.Fatalf("worker: %+v, result: %+v, progress: %v", result, s.result, s.totals)
	}
	got := rows(t, &s.out)
	if len(got) != 1003 || got[1][0] != "IT-1001" || got[1001][0] != "IT-1" || got[1002][0] != "IT-0" {
		t.Fatalf("unexpected order or scope, got %d worksheet rows", len(got))
	}
}
