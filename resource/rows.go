package resource

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"strings"

	"go.laravel.com/db"
)

// Read the selected aliases directly so a denied field is absent even from the JSON keys.
func (t Table) readRows(ctx context.Context, q *db.Query) ([]db.Values, error) {
	stmt, args, err := q.ToSQL(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.From(ctx).QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]db.Values, 0)
	if !rows.Next() {
		return result, rows.Err()
	}
	columns, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	kinds, err := t.resultTypes(ctx, columns)
	if err != nil {
		return nil, err
	}
	values, dest := make([]any, len(columns)), make([]any, len(columns))
	for i := range values {
		dest[i] = &values[i]
	}
	for {
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		row := make(db.Values, len(columns))
		for i, col := range columns {
			row[col.Name()] = columnValue(kinds[i], values[i])
		}
		result = append(result, row)
		if !rows.Next() {
			return result, rows.Err()
		}
	}
}

func (t Table) resultTypes(ctx context.Context, columns []*sql.ColumnType) ([]string, error) {
	var schemaTypes map[string]string
	kinds := make([]string, len(columns))
	for i, col := range columns {
		kind := col.DatabaseTypeName()
		if kind == "" && db.From(ctx).InTransaction() {
			// Laravel v0.2.0 buffers transactional rows and retains only their column names.
			if schemaTypes == nil {
				defs, err := db.From(ctx).Schema().Columns(ctx, t.TableName)
				if err != nil {
					return nil, err
				}
				schemaTypes = make(map[string]string, len(defs))
				for _, def := range defs {
					schemaTypes[def.Name] = def.Type
				}
			}
			kind = schemaTypes[t.Fields[col.Name()].column(col.Name())]
		}
		base, _, _ := strings.Cut(kind, "(")
		kinds[i] = strings.ToLower(base)
	}
	return kinds, nil
}

func columnValue(kind string, value any) any {
	switch kind {
	case "json", "jsonb":
		switch v := value.(type) {
		case []byte:
			return jsontext.Value(v)
		case string:
			return jsontext.Value(v)
		}
	case "char", "bpchar", "character", "character varying", "varchar", "tinytext", "text", "mediumtext", "longtext", "citext", "enum", "set", "numeric", "decimal":
		if b, ok := value.([]byte); ok {
			return string(b)
		}
	}
	return value
}
