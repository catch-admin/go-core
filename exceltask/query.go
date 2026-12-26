package exceltask

import (
	"context"
	"io"

	"go.laravel.com/model"

	"go.catchadmin.com/catchadmin/excel"
)

// QuerySheet builds a scoped, ordered model query and maps each model to a tagged row.
type QuerySheet[F, M, R any] interface {
	Name() string
	Query(context.Context, F) (*model.Builder[M], error)
	Map(M) R
}

// FromQuery adapts a model sheet for Export and ForExport. The query runs
// in the request or worker that writes the workbook.
func FromQuery[F, M, R any](sheet QuerySheet[F, M, R]) Exporter[F] {
	return queryExporter[F, M, R]{sheet}
}

type queryExporter[F, M, R any] struct {
	QuerySheet[F, M, R]
}

func (e queryExporter[F, M, R]) querySource() worksheet { return e.QuerySheet }

func (e queryExporter[F, M, R]) Export(ctx context.Context, filters F,
	dst io.Writer, opts ...excel.Option,
) (excel.Result, error) {
	q, err := e.Query(ctx, filters)
	if err != nil {
		return excel.Result{}, err
	}
	return excel.ExportBatches(ctx, dst, q.Chunk(ctx, 1000), e.Map, opts...)
}
