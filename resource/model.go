package resource

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"slices"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
)

// ListField permits client filtering or sorting. Column defaults to the public field name.
type ListField struct {
	Column string
	Filter Match
	Sort   bool
}

func (f ListField) column(name string) string { return cmp.Or(f.Column, name) }

// Paginate returns one page of a scoped Laravel model query. Models can opt into client filters
// and sorts with ListFields() map[string]ListField. T's JSON tags define the response.
// For a union of eligible records, pass a model query constrained by a subquery of their keys.
func Paginate[T any](ctx context.Context, query *model.Builder[T], input Query) (*pagination.Paginator[T], error) {
	page, err := input.page()
	if err != nil {
		return nil, err
	}
	q, err := modelListQuery(query, input)
	if err != nil {
		return nil, err
	}
	return q.Paginate(ctx, page)
}

func modelListQuery[T any](query *model.Builder[T], input Query) (*model.Builder[T], error) {
	if len(input.Fields) > 0 {
		return nil, errFixedFields
	}
	if query == nil {
		return nil, fmt.Errorf("resource: missing model query for %s", reflect.TypeFor[T]())
	}
	var fields map[string]ListField
	if m, ok := any(new(T)).(interface{ ListFields() map[string]ListField }); ok {
		fields = m.ListFields()
	}
	key, err := modelListKey[T](fields)
	if err != nil {
		return nil, err
	}
	if input.Sort != "" {
		query = query.Reorder()
	}
	// Scope keeps filters outside any OR branches supplied by the plugin.
	query = query.Scope(func(q *model.Builder[T]) *model.Builder[T] {
		q, err = applyListQuery(q, input, key, func(name string) ListField { return fields[name] })
		return q
	})
	return query, err
}

func modelListKey[T any](fields map[string]ListField) (string, error) {
	typ := reflect.TypeFor[T]()
	id, err := model.KeyField(typ)
	if err != nil {
		return "", err
	}
	columns := db.Fields(typ)
	for name, field := range fields {
		column := field.column(name)
		if !slices.ContainsFunc(columns, func(f db.Field) bool { return f.Column == column }) {
			return "", fmt.Errorf("resource: list field %q names unknown column %q on %s", name, column, typ)
		}
		if !field.Filter.valid() {
			return "", fmt.Errorf("unknown filter %q for resource field %q", field.Filter, name)
		}
	}
	for _, column := range columns {
		if slices.Equal(column.Index, id.Index) {
			return column.Column, nil
		}
	}
	return "", fmt.Errorf("resource: %s has no mapped ID column", typ)
}
