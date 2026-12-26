package exceltask

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"net/http"
	"strconv"

	"go.laravel.com/web"

	"go.catchadmin.com/catchadmin/api"
	"go.catchadmin.com/catchadmin/excel"
)

const XLSXContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

// Runner selects how to execute a single action. Its zero value runs inline.
type Runner struct {
	async         bool
	onImportError ImportErrorHandler
}

// ImportErrorHandler may return nil to use the default HTTP error response.
type ImportErrorHandler func(result excel.Result, err error) *web.Response

func Async() Runner               { return AsyncIf(true) }
func AsyncIf(enabled bool) Runner { return Runner{async: enabled} }

func OnImportError(handle ImportErrorHandler) Runner {
	return Runner{}.OnImportError(handle)
}

// OnImportError customizes HTTP import failures. Worker failures go to Store.Fail.
func (run Runner) OnImportError(handle ImportErrorHandler) Runner {
	run.onImportError = handle
	return run
}

// Template downloads the importer's column headers immediately.
func Template[R any](_ *web.Request, sheet Importer[R]) *web.Response {
	var dst bytes.Buffer
	if err := excel.Template[R](&dst); err != nil {
		return api.Fail(err)
	}
	return web.Attachment(sheet.Name()+"-template.xlsx", &dst).WithHeader("Content-Type", XLSXContentType)
}

func Export[F any](r *web.Request, sheet Exporter[F], filters F) *web.Response {
	return Runner{}.Export(r, sheet, filters)
}

func (run Runner) Export[F any](r *web.Request, sheet Exporter[F], filters F) *web.Response {
	if run.async {
		params, err := json.Marshal(filters)
		if err != nil {
			return api.Fail(err)
		}
		return run.enqueue(r, sheet, Request{Type: TypeExport, Params: params}, nil)
	}
	var dst bytes.Buffer
	if _, err := sheet.Export(r, filters, &dst); err != nil {
		return api.Fail(err)
	}
	return web.Attachment(sheet.Name()+".xlsx", &dst)
}

func Import[R any](r *web.Request, sheet Importer[R], file *web.Upload) *web.Response {
	return Runner{}.Import(r, sheet, file)
}

func (run Runner) Import[R any](r *web.Request, sheet Importer[R], file *web.Upload) *web.Response {
	if file == nil {
		return run.importError(r, excel.Result{}, http.ErrMissingFile)
	}
	src, err := file.Open()
	if err != nil {
		return run.importError(r, excel.Result{}, err)
	}
	defer src.Close()
	if run.async {
		return run.enqueue(r, sheet, Request{Type: TypeImport}, src)
	}
	var failures bytes.Buffer
	result, err := excel.Import(r, src, sheet.Import, excel.WithFailures(&failures))
	if err != nil {
		return run.importError(r, result, err)
	}
	if result.Failed > 0 {
		return web.Attachment(sheet.Name()+"-failures.xlsx", &failures).
			WithHeader("X-Import-Succeeded", strconv.Itoa(result.Succeeded)).
			WithHeader("X-Import-Failed", strconv.Itoa(result.Failed))
	}
	return api.OK(result)
}

func (run Runner) importError(r *web.Request, result excel.Result, err error) *web.Response {
	failure := importFailure(err)
	if run.onImportError != nil {
		if res := run.onImportError(result, err); res != nil {
			// Laravel reports web.Fail itself. A custom JSON response replaces that path.
			if failure == nil && res.Cause() == nil {
				r.Report(err)
			}
			return res
		}
	}
	if failure != nil {
		return api.Fail(failure)
	}
	status := web.StatusOf(err)
	if result.Total == 0 || status < http.StatusInternalServerError {
		return api.Fail(err)
	}
	r.Report(err)
	return api.FailWithData("", result, status)
}

// Submission is the success payload for a queued import or export.
type Submission struct {
	TaskID int64 `json:"task_id"`
}

func (run Runner) enqueue(r *web.Request, sheet worksheet, request Request, src io.Reader) *web.Response {
	request.Action = r.Route().Name
	id, err := submit(r, request, sheet, src)
	if err != nil {
		if request.Type == TypeImport {
			return run.importError(r, excel.Result{}, err)
		}
		return api.Fail(err)
	}
	return api.OK(Submission{TaskID: id})
}
