package exceltask

import (
	"go.laravel.com/web"

	"go.catchadmin.com/catchadmin/api"
	"go.catchadmin.com/catchadmin/excel"
)

// UploadFunc reads and validates the import file using the plugin's upload rules.
type UploadFunc func(*web.Request) (*web.Upload, error)

// TemplateHandler serves the import template immediately.
func TemplateHandler[R any](sheet Importer[R]) web.Handler {
	return func(r *web.Request) *web.Response {
		return Template(r, sheet)
	}
}

// ImportHandler validates the upload before running or submitting the import.
func (run Runner) ImportHandler[R any](sheet Importer[R], upload UploadFunc) web.Handler {
	return func(r *web.Request) *web.Response {
		file, err := upload(r)
		if err != nil {
			return run.importError(r, excel.Result{}, err)
		}
		return run.Import(r, sheet, file)
	}
}

// ExportHandler binds and validates the filter struct from the request body.
func (run Runner) ExportHandler[F any](sheet Exporter[F]) web.Handler {
	return func(r *web.Request) *web.Response {
		filters, err := r.Validate[F]()
		if err != nil {
			return api.Fail(err)
		}
		return run.Export(r, sheet, filters)
	}
}
