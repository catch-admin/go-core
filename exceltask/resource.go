package exceltask

import (
	"fmt"

	"go.laravel.com/web"
)

// Resource describes a model-backed worksheet. Only explicitly selected actions are exposed.
func Resource[F, M, R any, S QuerySheet[F, M, R]](name string, sheet S) Builder[F, R] {
	importer, _ := any(sheet).(Importer[R])
	return Builder[F, R]{name: name, importer: importer, exporter: FromQuery(sheet)}
}

// Builder selects the actions to bind together for HTTP and the worker.
type Builder[F, R any] struct {
	name     string
	importer Importer[R]
	exporter Exporter[F]
	upload   UploadFunc
	export   bool
}

// Import enables template download and upload for the same row type as Map.
func (b Builder[F, R]) Import(upload UploadFunc) Builder[F, R] {
	if b.importer == nil {
		panic(fmt.Sprintf("exceltask: %q must implement Import for the row returned by Map", b.name))
	}
	if upload == nil {
		panic(fmt.Sprintf("exceltask: %q requires an upload validator", b.name))
	}
	b.upload = upload
	return b
}

func (b Builder[F, R]) Export() Builder[F, R] {
	b.export = true
	return b
}

func (b Builder[F, R]) Async() Registration { return b.bind(Async()) }
func (b Builder[F, R]) Sync() Registration  { return b.bind(Runner{}) }

// Registration contains one resource's explicitly enabled actions, in menu order.
type Registration struct {
	Name    string
	Actions []Action
}

// Action keeps an HTTP handler and its optional worker together. Only imports have a template.
type Action struct {
	Type     Type
	Template web.Handler
	Handle   web.Handler
	Task     *Handler
}

func (b Builder[F, R]) bind(run Runner) Registration {
	r := Registration{Name: b.name}
	if b.upload != nil {
		a := Action{
			Type:     TypeImport,
			Template: TemplateHandler(b.importer),
			Handle:   run.ImportHandler(b.importer, b.upload),
		}
		if run.async {
			a.Task = new(ForImport(b.importer))
			a.Task.upload = b.upload
		}
		r.Actions = append(r.Actions, a)
	}
	if b.export {
		a := Action{Type: TypeExport, Handle: run.ExportHandler(b.exporter)}
		if run.async {
			a.Task = new(ForExport(b.exporter))
		}
		r.Actions = append(r.Actions, a)
	}
	if len(r.Actions) == 0 {
		panic(fmt.Sprintf("exceltask: %q requires Import or Export", b.name))
	}
	return r
}
