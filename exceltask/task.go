// Package exceltask runs Excel actions immediately or through Laravel's queue.
package exceltask

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"reflect"

	"go.catchadmin.com/catchadmin/access"
	"go.catchadmin.com/catchadmin/excel"
)

type Type string

const (
	TypeImport Type = "import"
	TypeExport Type = "export"
)

// Request is the serializable part of a task. Action is the submitting route's name.
type Request struct {
	Action string
	Name   string // Base name for task display and downloads.
	Type   Type
	Params jsontext.Value
}

// Work is opened by Store.Start in the worker. Source is used only for imports.
// The worker closes both streams before completing the task.
type Work struct {
	Request
	Subject  access.Subject
	Source   io.ReadCloser
	Output   io.WriteCloser
	Progress excel.Progress
}

// Store is supplied once by the plugin that owns the task table and private files.
type Store interface {
	// Create saves the caller and copies the optional upload before returning.
	Create(ctx context.Context, request Request, source io.Reader) (int64, error)
	// Start claims the task and rechecks the caller's permission for its action.
	Start(ctx context.Context, id int64) (Work, error)
	// Complete publishes the export or, for rejected rows, the correction file.
	Complete(ctx context.Context, id int64, result excel.Result) error
	// Fail records a dispatch or worker failure. Repeated calls must be harmless.
	Fail(ctx context.Context, id int64, cause error) error
}

// Importer handles one decoded row. Name is the base name for downloads.
type Importer[R any] interface {
	Name() string
	Import(context.Context, R) error
}

// Exporter receives the same typed filters in the HTTP request and the worker.
// Pass opts to excel.Export or excel.ExportBatches to report progress.
type Exporter[F any] interface {
	Name() string
	Export(ctx context.Context, filters F, dst io.Writer, opts ...excel.Option) (excel.Result, error)
}

type worksheet interface {
	Name() string
}

// Handler binds an action to the worksheet code compiled into this application.
type Handler struct {
	kind    Type
	sheet   worksheet
	run     func(context.Context, Work) (excel.Result, error)
	filters reflect.Type
	upload  UploadFunc
}

// HTTPInput describes the export filters or the registered import validator.
// Standalone import workers have no HTTP binding.
func (h Handler) HTTPInput() (filters reflect.Type, upload UploadFunc) {
	return h.filters, h.upload
}

func ForImport[R any](sheet Importer[R]) Handler {
	run := func(ctx context.Context, work Work) (excel.Result, error) {
		return excel.Import(ctx, work.Source, sheet.Import,
			excel.WithFailures(work.Output), excel.WithProgress(work.Progress))
	}
	return Handler{kind: TypeImport, sheet: sheet, run: run}
}

func ForExport[F any](sheet Exporter[F]) Handler {
	run := func(ctx context.Context, work Work) (excel.Result, error) {
		var filters F
		if err := json.Unmarshal(work.Params, &filters, json.RejectUnknownMembers(true)); err != nil {
			return excel.Result{}, err
		}
		return sheet.Export(ctx, filters, work.Output, excel.WithProgress(work.Progress))
	}
	return Handler{kind: TypeExport, sheet: sheet, run: run, filters: reflect.TypeFor[F]()}
}
