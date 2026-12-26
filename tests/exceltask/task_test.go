package exceltask_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	"github.com/xuri/excelize/v2"
	"go.catchadmin.com/catchadmin"
	"go.catchadmin.com/catchadmin/access"
	"go.catchadmin.com/catchadmin/api"
	"go.catchadmin.com/catchadmin/excel"
	"go.catchadmin.com/catchadmin/exceltask"
	"go.catchadmin.com/catchadmin/plugin"
	"go.catchadmin.com/catchadmin/tests/testapp"
)

type row struct {
	Name string `excel:"岗位名称"`
}

type filters struct {
	Name string `json:"name"`
}

func (f *filters) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Name, rule.Max(128).Message("岗位名称过长")))
}

type positions struct {
	saved []row
	actor string
}

func (*positions) Name() string { return "positions" }

func (p *positions) Import(ctx context.Context, r row) error {
	if r.Name == "重复" {
		return excel.Reject("名称重复")
	}
	if r.Name == "中断" {
		return errors.New("storage unavailable")
	}
	p.actor = access.Current(ctx).ID
	p.saved = append(p.saved, r)
	return nil
}

func (p *positions) Export(ctx context.Context, f filters, dst io.Writer, opts ...excel.Option) (excel.Result, error) {
	p.actor = access.Current(ctx).ID
	return excel.Export(ctx, dst, []row{{f.Name}}, opts...)
}

type output struct {
	bytes.Buffer
	closed   bool
	closeErr error
}

func (w *output) Close() error {
	w.closed = true
	return w.closeErr
}

// The test store holds a single task. The real store belongs to the admin plugin.
type store struct {
	req              exceltask.Request
	subject          access.Subject
	source           []byte
	out              output
	progress, result excel.Result
	totals           []int
	failure          error
	startErr         error
	failErr          error
}

func (s *store) Create(ctx context.Context, req exceltask.Request, src io.Reader) (int64, error) {
	s.req = req
	s.subject = *access.Current(ctx)
	if src != nil {
		var err error
		s.source, err = io.ReadAll(src)
		if err != nil {
			return 0, err
		}
	}
	return 41, nil
}

func (s *store) Start(_ context.Context, id int64) (exceltask.Work, error) {
	if s.startErr != nil {
		return exceltask.Work{}, s.startErr
	}
	if id != 41 {
		return exceltask.Work{}, errors.New("wrong task id")
	}
	work := exceltask.Work{
		Request: s.req, Subject: s.subject, Output: &s.out,
		Progress: func(result excel.Result) {
			s.progress = result
			s.totals = append(s.totals, result.Total)
		},
	}
	if s.source != nil {
		work.Source = io.NopCloser(bytes.NewReader(s.source))
	}
	return work, nil
}

func (s *store) Complete(_ context.Context, _ int64, result excel.Result) error {
	if !s.out.closed {
		return errors.New("output still open")
	}
	s.result = result
	return nil
}

func (s *store) Fail(_ context.Context, _ int64, cause error) error {
	s.failure = cause
	return s.failErr
}

func host(t *testing.T, store exceltask.Store) (*laraveltest.Client, *positions) {
	t.Helper()
	return hostWithImportError(t, store, nil)
}

func positionFile(r *web.Request) (*web.Upload, error) {
	var form struct {
		File *web.Upload `json:"file"`
	}
	err := r.ValidateInto(&form, rule.Field(&form.File, rule.Extensions("xlsx").Message("请选择 XLSX 文件")))
	return form.File, err
}

func hostWithImportError(t *testing.T, store exceltask.Store, handle exceltask.ImportErrorHandler) (*laraveltest.Client, *positions) {
	t.Helper()
	sheet := new(positions)
	entry := plugin.Entry{
		Manifest: plugin.Manifest{ID: "people", Version: "1.0.0"},
		Plugin: plugin.Definition{
			ExcelTaskStore: store,
			ExcelTasks: map[string]exceltask.Handler{
				"positions.import": exceltask.ForImport(sheet),
				"positions.export": exceltask.ForExport(sheet),
			},
			Routes: func(router *routing.Router) {
				inline := exceltask.OnImportError(handle)
				async := exceltask.Async().OnImportError(handle)
				router.Get("/template", exceltask.TemplateHandler(sheet)).Name("positions.template")
				router.Post("/import", inline.ImportHandler(sheet, positionFile)).Name("positions.upload")
				router.Post("/queued-import", async.ImportHandler(sheet, positionFile)).Name("positions.import")
				router.Get("/export", func(r *web.Request) *web.Response {
					f, err := r.Query[filters]()
					if err != nil {
						return web.Fail(err)
					}
					return exceltask.AsyncIf(f.Name == "会计").Export(r, sheet, f)
				}).Name("positions.export")
				router.Get("/unregistered", func(r *web.Request) *web.Response {
					return exceltask.Async().Export(r, sheet, filters{})
				}).Name("positions.other")
				router.Get("/list", func(r *web.Request) *web.Response {
					return exceltask.Export(r, sheet, filters{Name: "hr"})
				}).Name("positions.list")
			},
		},
	}
	return taskClient(t, entry), sheet
}

func taskClient(t *testing.T, entry plugin.Entry, migrations ...db.Migration) *laraveltest.Client {
	t.Helper()
	client := testapp.New(t, laravel.Options{
		Packages:   []laravel.Package{catchadmin.ServiceProvider(entry)},
		Migrations: append([]db.Migration{{Name: "create_jobs", Run: queue.CreateTables}}, migrations...),
	}, laraveltest.Env(map[string]string{"QUEUE_CONNECTION": "database", "DB_QUEUE": "excel-tests"}))
	ctx := client.Context()
	if err := catchadmin.From(ctx).Enable(ctx, "people"); err != nil {
		t.Fatal(err)
	}
	return client.WithContext(func(ctx context.Context) context.Context {
		return access.WithSubject(ctx, &access.Subject{ID: "52"})
	})
}

func upload(t *testing.T, rows ...row) webtest.File {
	t.Helper()
	var data bytes.Buffer
	if _, err := excel.Export(t.Context(), &data, rows); err != nil {
		t.Fatal(err)
	}
	return webtest.File{Field: "file", Name: "positions.xlsx", Content: data.Bytes()}
}

func rows(t *testing.T, data io.Reader) [][]string {
	t.Helper()
	f, err := excelize.OpenReader(data)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	result, err := f.GetRows(f.GetSheetName(0))
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestSyncActionsNeedNoTaskStore(t *testing.T) {
	client, sheet := host(t, nil)
	queued := queuetest.New(client)
	client.Get("/admin/list").AssertOK().AssertDownload("positions.xlsx")
	template := client.Get("/admin/template").AssertOK().AssertDownload("positions-template.xlsx")
	if got := rows(t, strings.NewReader(template.Body)); len(got) != 1 || got[0][0] != "岗位名称" {
		t.Fatal(got)
	}
	download := client.Get("/admin/export?name=hr").AssertOK().AssertDownload("positions.xlsx")
	if got := rows(t, strings.NewReader(download.Body)); len(got) != 2 || got[1][0] != "hr" {
		t.Fatal(got)
	}
	client.Upload("/admin/import", nil, upload(t, row{"会计"})).AssertOK().
		AssertJSONPath("data.total", 1).AssertJSONPath("data.succeeded", 1).AssertJSONPath("data.failed", 0)
	bad := client.Upload("/admin/import", nil, upload(t, row{"出纳"}, row{"重复"})).AssertOK().
		AssertDownload("positions-failures.xlsx").AssertHeader("X-Import-Succeeded", "1").AssertHeader("X-Import-Failed", "1")
	if got := rows(t, strings.NewReader(bad.Body)); len(got) != 2 || !slices.Equal(got[1], []string{"重复", "3", "名称重复"}) {
		t.Fatal(got)
	}
	if !slices.Equal(sheet.saved, []row{{"会计"}, {"出纳"}}) {
		t.Fatal(sheet.saved)
	}
	queued.AssertNothingPushed()
}

func TestQueuedImportRestoresSubjectAndWritesFailures(t *testing.T) {
	s := new(store)
	client, sheet := host(t, s)
	queued := queuetest.New(client)
	client.Upload("/admin/queued-import", nil, upload(t, row{"会计"}, row{"重复"})).
		AssertOK().AssertJSONPath("data.task_id", 41)
	queued.AssertPushedTimes[exceltask.RunTask](1)
	if len(sheet.saved) != 0 || s.req.Type != exceltask.TypeImport || s.req.Action != "positions.import" || s.req.Name != sheet.Name() {
		t.Fatalf("before worker: %+v, %+v", s.req, sheet.saved)
	}
	job := queued.Pushed[exceltask.RunTask]()[0].Job
	client.Attempt(job).AssertSucceeded()
	want := excel.Result{Total: 2, Succeeded: 1, Failed: 1}
	if s.result != want || s.progress != want || sheet.actor != "52" || !slices.Equal(sheet.saved, []row{{"会计"}}) {
		t.Fatalf("result %+v, progress %+v, sheet %+v", s.result, s.progress, sheet)
	}
	if got := rows(t, &s.out); len(got) != 2 || !slices.Equal(got[1], []string{"重复", "3", "名称重复"}) {
		t.Fatal(got)
	}
}

func TestQueuedExportRestoresFilters(t *testing.T) {
	s := new(store)
	client, sheet := host(t, s)
	queued := queuetest.New(client)
	client.Get("/admin/export?name=会计").AssertOK().AssertJSONPath("data.task_id", 41)
	queued.AssertPushed[exceltask.RunTask](func(job queuetest.Job[exceltask.RunTask]) bool { return job.Job.TaskID == 41 })
	if sheet.actor != "" || s.req.Type != exceltask.TypeExport || s.req.Action != "positions.export" || s.req.Name != sheet.Name() {
		t.Fatalf("before worker: %+v, %+v", s.req, sheet)
	}
	client.Attempt(exceltask.RunTask{TaskID: 41}).AssertSucceeded()
	if s.result != (excel.Result{Total: 1, Succeeded: 1}) || s.progress != s.result || sheet.actor != "52" {
		t.Fatalf("result %+v, progress %+v, actor %s", s.result, s.progress, sheet.actor)
	}
	if got := rows(t, &s.out); len(got) != 2 || got[1][0] != "会计" {
		t.Fatal(got)
	}
}

func processNext(t *testing.T, client *laraveltest.Client) queue.Processed {
	t.Helper()
	ctx := client.Context()
	worker, err := queue.From(ctx).Worker("database")
	if err != nil {
		t.Fatal(err)
	}
	job, err := worker.Reserve(ctx, []string{"excel-tests"})
	if err != nil || job == nil {
		t.Fatalf("reserve job: %v, %v", job, err)
	}
	result, err := worker.Process(ctx, job)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestDatabaseQueueRunsRegisteredTask(t *testing.T) {
	s := new(store)
	client, sheet := host(t, s)
	client.Get("/admin/export?name=会计").AssertOK().AssertJSONPath("data.task_id", 41)
	if sheet.actor != "" {
		t.Fatal("export ran during submission")
	}
	result := processNext(t, client)
	if result.Name != "go.catchadmin.com/catchadmin/exceltask.RunTask" {
		t.Fatalf("queue job name changed: %q", result.Name)
	}
	if result.Outcome != queue.Succeeded || result.Err != nil || s.result.Succeeded != 1 || sheet.actor != "52" {
		t.Fatalf("worker: %+v, result: %+v, actor %s", result, s.result, sheet.actor)
	}
}

func TestWorkerChecksPluginAgain(t *testing.T) {
	s := new(store)
	client, sheet := host(t, s)
	client.Get("/admin/export?name=会计").AssertOK()
	ctx := client.Context()
	if err := catchadmin.From(ctx).Disable(ctx, "people"); err != nil {
		t.Fatal(err)
	}
	result := processNext(t, client)
	if result.Outcome != queue.Failed || s.failure == nil || !strings.Contains(s.failure.Error(), "disabled") || sheet.actor != "" || !s.out.closed {
		t.Fatalf("worker: %+v, failure: %v, actor %s", result, s.failure, sheet.actor)
	}
}

func TestWorkerFailsIfOutputCannotClose(t *testing.T) {
	s := new(store)
	s.out.closeErr = errors.New("file not saved")
	client, _ := host(t, s)
	client.Get("/admin/export?name=会计").AssertOK()
	result := processNext(t, client)
	if result.Outcome != queue.Failed || !errors.Is(s.failure, s.out.closeErr) || s.result.Total != 0 {
		t.Fatalf("worker: %+v, failure: %v, completed: %+v", result, s.failure, s.result)
	}
}

func TestQueuedActionRequiresStore(t *testing.T) {
	client, _ := host(t, nil)
	queued := queuetest.New(client)
	res := client.Get("/admin/export?name=会计").AssertServerError()
	if !errors.Is(res.Cause, exceltask.ErrNoStore) {
		t.Fatalf("missing store: %v", res.Cause)
	}
	queued.AssertNothingPushed()
}

func TestQueuedActionRequiresRegisteredHandler(t *testing.T) {
	s := new(store)
	client, _ := host(t, s)
	queued := queuetest.New(client)
	client.Get("/admin/unregistered").AssertServerError()
	if s.req.Action != "" {
		t.Fatalf("unregistered action created a task: %+v", s.req)
	}
	queued.AssertNothingPushed()
}

func TestWorkerStopsWhenStoreDeniesExecution(t *testing.T) {
	s := new(store)
	client, sheet := host(t, s)
	client.Upload("/admin/queued-import", nil, upload(t, row{"会计"})).AssertOK()
	s.startErr = errors.New("permission revoked")
	result := processNext(t, client)
	if result.Outcome != queue.Failed || !errors.Is(s.failure, s.startErr) || len(sheet.saved) != 0 {
		t.Fatalf("worker: %+v, failure: %v, saved: %+v", result, s.failure, sheet.saved)
	}
}

func TestInterruptedImportKeepsProgressBeforeFirstBatch(t *testing.T) {
	s := new(store)
	client, sheet := host(t, s)
	file := upload(t, row{"会计"}, row{"重复"}, row{"中断"}, row{"出纳"})
	client.Upload("/admin/queued-import", nil, file).AssertOK()
	result := processNext(t, client)
	want := excel.Result{Total: 2, Succeeded: 1, Failed: 1}
	if result.Outcome != queue.Failed || s.failure == nil || s.progress != want ||
		s.result.Total != 0 || !slices.Equal(sheet.saved, []row{{"会计"}}) {
		t.Fatalf("worker: %+v, progress: %+v, saved: %+v", result, s.progress, sheet.saved)
	}
}

func TestTaskDeclarationsBelongToOneHost(t *testing.T) {
	entry := plugin.Entry{
		Manifest: plugin.Manifest{ID: "people", Version: "1.0.0"},
		Plugin:   plugin.Definition{ExcelTaskStore: new(store)},
	}
	other := plugin.Entry{
		Manifest: plugin.Manifest{ID: "reports", Version: "1.0.0"},
		Plugin:   plugin.Definition{ExcelTaskStore: new(store)},
	}
	if _, err := plugin.NewCatalog(entry, other); err == nil {
		t.Fatal("accepted two task stores")
	}
	entry.Plugin.ExcelTasks = map[string]exceltask.Handler{"missing.route": exceltask.ForImport(new(positions))}
	if _, err := plugin.NewCatalog(entry); err == nil {
		t.Fatal("accepted a task without its route")
	}
}

func TestQueuedExportRejectsDifferentHandlerWithSameName(t *testing.T) {
	type otherPositions struct{ *positions }
	s := new(store)
	client, sheet := host(t, s)
	queued := queuetest.New(client)
	service := laravel.ServicesOf[*exceltask.Service](client.Context())
	service.Lookup = func(context.Context, string) (exceltask.Handler, error) {
		return exceltask.ForExport(otherPositions{sheet}), nil
	}

	client.Get("/admin/export?name=会计").AssertServerError()
	if s.req.Action != "" {
		t.Fatalf("mismatched handler created a task: %+v", s.req)
	}
	queued.AssertNothingPushed()
}

func TestWorkerRejectsUnknownExportFilters(t *testing.T) {
	s := new(store)
	client, sheet := host(t, s)
	client.Get("/admin/export?name=会计").AssertOK()
	s.req.Params = []byte(`{"department":13}`)

	result := processNext(t, client)
	if result.Outcome != queue.Failed || s.failure == nil || sheet.actor != "" || s.out.Len() != 0 {
		t.Fatalf("worker: %+v, failure: %v, actor: %q, bytes: %d", result, s.failure, sheet.actor, s.out.Len())
	}
}

func TestSyncImportReportsPartialProgress(t *testing.T) {
	client, sheet := host(t, nil)
	file := upload(t, row{"会计"}, row{"重复"}, row{"中断"}, row{"出纳"})
	res := client.Upload("/admin/import", nil, file)
	res.AssertStatus(500).AssertJSONPath("code", 500).AssertJSONPath("msg", "Internal Server Error").
		AssertJSONPath("data.total", 2).AssertJSONPath("data.succeeded", 1).AssertJSONPath("data.failed", 1)
	if !slices.Equal(sheet.saved, []row{{"会计"}}) {
		t.Fatalf("saved: %+v, response: %s", sheet.saved, res.Body)
	}
	if len(res.Reported) != 1 || !strings.Contains(res.Reported[0].Error(), "storage unavailable") ||
		strings.Contains(res.Body, "storage unavailable") {
		t.Fatalf("reported: %v, response: %s", res.Reported, res.Body)
	}
}

func TestSyncImportFailsBeforeAnyRowsAreSaved(t *testing.T) {
	client, sheet := host(t, nil)
	res := client.Upload("/admin/import", nil, upload(t, row{"中断"}, row{"出纳"}))
	res.AssertStatus(500).AssertJSONPath("code", 500).AssertJSONPath("msg", "服务器内部错误，请稍后重试")
	if len(sheet.saved) != 0 {
		t.Fatalf("unexpected saved rows: %+v", sheet.saved)
	}
}

func uploadHeaders(t *testing.T, headers ...any) webtest.File {
	t.Helper()
	book := excelize.NewFile()
	defer book.Close()
	if len(headers) > 0 {
		if err := book.SetSheetRow("Sheet1", "A1", &headers); err != nil {
			t.Fatal(err)
		}
	}
	data, err := book.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	return webtest.File{Field: "file", Name: "positions.xlsx", Content: data.Bytes()}
}

func TestImportRejectsMissingFile(t *testing.T) {
	client, _ := host(t, nil)
	client.Upload("/admin/import", nil).AssertUnprocessable().
		AssertJSONPath("msg", "请选择要导入的文件").AssertJSONPath("data", nil).AssertNothingReported()
	client.WithHeader("Accept-Language", "en").Upload("/admin/import", nil).AssertUnprocessable().
		AssertJSONPath("msg", "Select a file to import.").AssertJSONPath("data", nil).AssertNothingReported()
}

func TestImportHandlerValidatesBeforeSubmitting(t *testing.T) {
	s := new(store)
	var uploadErr error
	client, _ := hostWithImportError(t, s, func(_ excel.Result, err error) *web.Response {
		uploadErr = err
		return nil
	})
	queued := queuetest.New(client)
	file := upload(t, row{"会计"})
	file.Name = "positions.csv"
	client.Upload("/admin/queued-import", nil, file).AssertUnprocessable().
		AssertJSONPath("msg", "请选择 XLSX 文件")
	if uploadErr == nil || s.req.Action != "" {
		t.Fatalf("upload error: %v, task: %+v", uploadErr, s.req)
	}
	queued.AssertNothingPushed()
}

func TestSyncImportReturnsWorkbookError(t *testing.T) {
	client, sheet := host(t, nil)
	file := upload(t, row{"会计"})
	file.Content = file.Content[:len(file.Content)/2]
	client.Upload("/admin/import", nil, file).AssertUnprocessable().
		AssertJSONPath("code", 422).AssertJSONPath("msg", "请上传有效的 XLSX 文件").AssertNothingReported()

	// An OLE header makes Excelize try to open a legacy or encrypted workbook.
	file.Content = []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}
	client.Upload("/admin/import", nil, file).AssertUnprocessable().
		AssertJSONPath("msg", "请上传有效的 XLSX 文件").AssertNothingReported()
	if len(sheet.saved) != 0 {
		t.Fatalf("invalid workbook saved rows: %+v", sheet.saved)
	}
}

func TestSyncImportRejectsInvalidHeaders(t *testing.T) {
	client, sheet := host(t, nil)
	for _, tc := range []struct {
		headers []any
		kind    string
		column  string
		message string
	}{
		{nil, "missing_header_row", "", "缺少表头，请使用导入模板"},
		{[]any{"名称"}, "missing_header", "岗位名称", "缺少「岗位名称」列"},
		{[]any{"岗位名称", "岗位名称"}, "duplicate_header", "岗位名称", "「岗位名称」列重复"},
	} {
		res := client.Upload("/admin/import", nil, uploadHeaders(t, tc.headers...))
		res.AssertUnprocessable().AssertJSONPath("code", 422).AssertJSONPath("msg", tc.message).
			AssertJSONPath("data.kind", tc.kind).AssertNothingReported()
		if tc.column != "" {
			res.AssertJSONPath("data.column", tc.column)
		}
	}
	client.WithHeader("Accept-Language", "en").Upload("/admin/import", nil, uploadHeaders(t, "名称")).
		AssertUnprocessable().AssertJSONPath("msg", "Missing column “岗位名称”.").
		AssertJSONPath("data.kind", "missing_header").AssertJSONPath("data.column", "岗位名称")
	if len(sheet.saved) != 0 {
		t.Fatalf("invalid headers saved rows: %+v", sheet.saved)
	}
}

func TestImportErrorHandlerMayOverrideOrUseDefault(t *testing.T) {
	client, _ := hostWithImportError(t, nil, func(result excel.Result, err error) *web.Response {
		if errors.Is(err, zip.ErrFormat) {
			return api.Fail("请上传有效的岗位工作簿", http.StatusUnprocessableEntity)
		}
		if header, ok := errors.AsType[*excel.HeaderError](err); ok && header.Kind == excel.MissingHeader {
			return api.Fail("岗位模板缺少"+header.Column, http.StatusUnprocessableEntity)
		}
		if result.Succeeded > 0 {
			return api.FailWithData("请核对已保存的岗位", result, http.StatusConflict)
		}
		return nil
	})
	file := webtest.File{Field: "file", Name: "positions.xlsx", Content: []byte("invalid")}
	client.Upload("/admin/import", nil, file).AssertUnprocessable().
		AssertJSONPath("msg", "请上传有效的岗位工作簿").AssertNothingReported()
	client.Upload("/admin/import", nil, uploadHeaders(t, "名称")).
		AssertUnprocessable().AssertJSONPath("msg", "岗位模板缺少岗位名称").AssertNothingReported()
	client.Upload("/admin/import", nil, uploadHeaders(t)).
		AssertUnprocessable().AssertJSONPath("data.kind", "missing_header_row").AssertNothingReported()
	res := client.Upload("/admin/import", nil, upload(t, row{"会计"}, row{"中断"}))
	res.AssertConflict().AssertJSONPath("msg", "请核对已保存的岗位").AssertJSONPath("data.succeeded", 1)
	if len(res.Reported) != 1 || !strings.Contains(res.Reported[0].Error(), "storage unavailable") {
		t.Fatalf("reported: %v", res.Reported)
	}
}

func TestSyncQueuePreservesImportErrors(t *testing.T) {
	sheet := new(positions)
	s := new(store)
	entry := plugin.Entry{
		Manifest: plugin.Manifest{ID: "people", Version: "1.0.0"},
		Plugin: plugin.Definition{
			ExcelTaskStore: s,
			ExcelTasks:     map[string]exceltask.Handler{"positions.import": exceltask.ForImport(sheet)},
			Routes: func(router *routing.Router) {
				router.Post("/import", exceltask.Async().ImportHandler(sheet, positionFile)).Name("positions.import")
			},
		},
	}
	client := testapp.New(t, laravel.Options{Packages: []laravel.Package{catchadmin.ServiceProvider(entry)}})
	if err := catchadmin.From(client.Context()).Enable(client.Context(), "people"); err != nil {
		t.Fatal(err)
	}
	client = client.WithContext(func(ctx context.Context) context.Context {
		return access.WithSubject(ctx, &access.Subject{ID: "52"})
	})

	client.Upload("/admin/import", nil, uploadHeaders(t, "名称")).AssertUnprocessable().
		AssertJSONPath("data.kind", "missing_header").AssertJSONPath("data.column", "岗位名称")
	client.Upload("/admin/import", nil, webtest.File{Field: "file", Name: "positions.xlsx", Content: []byte("invalid")}).
		AssertUnprocessable().AssertJSONPath("msg", "请上传有效的 XLSX 文件")
	client.Upload("/admin/import", nil, upload(t, row{"中断"})).AssertServerError()

	s.failErr = errors.New("cannot record failure")
	client.Upload("/admin/import", nil, uploadHeaders(t, "名称")).AssertServerError()
}

func TestImportHandlerStaysInHTTPRequest(t *testing.T) {
	s := new(store)
	called := false
	client, _ := hostWithImportError(t, s, func(excel.Result, error) *web.Response {
		called = true
		return nil
	})
	file := upload(t, row{"中断"})
	client.Upload("/admin/queued-import", nil, file).AssertOK()
	outcome := processNext(t, client)
	if called || outcome.Outcome != queue.Failed || s.failure == nil {
		t.Fatalf("callback: %v, worker: %+v, failure: %v", called, outcome, s.failure)
	}
}
