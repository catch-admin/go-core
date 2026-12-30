package resource

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"

	"go.catchadmin.com/catchadmin/api"
	"go.laravel.com/db"
	"go.laravel.com/pagination"
)

// Query carries typed, plugin-validated input. Current and Size default to 1 and 20.
type Query struct {
	Current, Size int
	Fields        []string
	Filters       map[string]any
	Sort          string
	Desc          bool
}

// Paginate returns a page of the table's visible rows and fields.
func (t Table) Paginate(ctx context.Context, input Query) (*pagination.Paginator[db.Values], error) {
	page, err := input.page()
	if err != nil {
		return nil, err
	}
	q, err := t.selectQuery(ctx, OpList, input)
	if err != nil {
		return nil, err
	}
	return q.PaginateFunc(ctx, page, t.readRows)
}

func (q Query) page() (pagination.Page, error) {
	page := pagination.Page{Number: cmp.Or(q.Current, 1), Size: cmp.Or(q.Size, api.DefaultPageSize)}
	if page.Number < 1 || page.Size < 1 || page.Size > 100 || page.Number-1 > math.MaxInt/page.Size {
		return pagination.Page{}, errInvalidPage
	}
	return page, nil
}

func (t Table) Detail(ctx context.Context, id int64) (db.Values, error) {
	q, err := t.selectQuery(ctx, OpDetail, Query{})
	if err != nil {
		return nil, err
	}
	rows, err := t.readRows(ctx, q.WhereEq(t.key(), id).Limit(1))
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errNotFound
	}
	return rows[0], nil
}

func (t Table) Export(ctx context.Context, input Query) ([]db.Values, error) {
	q, err := t.selectQuery(ctx, OpExport, input)
	if err != nil {
		return nil, err
	}
	return t.readRows(ctx, q)
}

func (t Table) scoped(ctx context.Context, op Operation) (*db.Query, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	table := db.Table(t.TableName)
	q := table
	for _, scope := range []Scope{t.Scope, t.Narrow} {
		if scope == nil {
			continue
		}
		sub, err := scope(ctx, op, table)
		if err != nil {
			return nil, err
		}
		if sub == nil {
			return nil, fmt.Errorf("resource %s: empty scope for %s", t.TableName, op)
		}
		q = q.WhereIn(t.key(), sub.Reselect(t.TableName+"."+t.key()))
	}
	return q, nil
}

func (t Table) selectQuery(ctx context.Context, op Operation, input Query) (*db.Query, error) {
	q, err := t.scoped(ctx, op)
	if err != nil {
		return nil, err
	}
	cols, err := t.projection(ctx, op, input.Fields)
	if err != nil {
		return nil, err
	}
	return applyListQuery(q.Reselect(cols...), input, t.TableName+"."+t.key(), func(name string) ListField {
		if !t.allows(ctx, op, name) {
			return ListField{}
		}
		f := t.Fields[name]
		return ListField{Column: t.TableName + "." + f.column(name), Filter: f.Filter, Sort: f.Sort}
	})
}

type listBuilder[B any] interface {
	WhereEq(string, any) B
	WhereNull(string) B
	WhereIn(string, any) B
	WhereContains(string, string) B
	WhereLike(string, string, bool) B
	OrderBy(string) B
	OrderByDesc(string) B
}

func applyListQuery[B listBuilder[B]](q B, input Query, key string, field func(string) ListField) (B, error) {
	for _, name := range slices.Sorted(maps.Keys(input.Filters)) {
		filtered, err := filter(q, name, field(name), input.Filters[name])
		if err != nil {
			return q, err
		}
		q = filtered
	}
	if input.Sort != "" {
		f := field(input.Sort)
		if !f.Sort {
			return q, sortUnavailable(input.Sort)
		}
		column := f.column(input.Sort)
		if input.Desc {
			q = q.OrderByDesc(column)
		} else {
			q = q.OrderBy(column)
		}
		if column == key {
			return q, nil
		}
	}
	return q.OrderBy(key), nil
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

// LikePattern builds a backslash-escaped LIKE pattern for Contains, Prefix or Suffix.
// Prefer WhereContains for literal substrings across database drivers.
func (m Match) LikePattern(value string) string {
	pattern := likeEscaper.Replace(value)
	if m == Contains || m == Suffix {
		pattern = "%" + pattern
	}
	if m == Contains || m == Prefix {
		pattern += "%"
	}
	return pattern
}

func filter[B listBuilder[B]](q B, name string, field ListField, v any) (B, error) {
	col := field.column(name)
	switch field.Filter {
	case "":
		return q, filterUnavailable(name)
	case Equal:
		if v == nil {
			return q.WhereNull(col), nil
		}
		return q.WhereEq(col, v), nil
	case OneOf:
		kind := reflect.ValueOf(v).Kind()
		if kind != reflect.Slice && kind != reflect.Array {
			return q, listRequired(name)
		}
		return q.WhereIn(col, v), nil
	default:
		value, ok := v.(string)
		if !ok {
			return q, textRequired(name)
		}
		if field.Filter == Contains {
			return q.WhereContains(col, value), nil
		}
		return q.WhereLike(col, field.Filter.LikePattern(value), false), nil
	}
}
