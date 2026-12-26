// Package resource provides model pagination and scoped table operations for CatchAdmin.
package resource

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"go.catchadmin.com/catchadmin/access"
	"go.laravel.com/db"
)

var identifier = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// Field names in Table.Fields are the public keys. Column defaults to that key.
type Field struct {
	Column            string
	Read, Write, Sort bool
	Filter            Match
}

type Match string

const (
	Equal    Match = "equal"
	Contains Match = "contains"
	Prefix   Match = "prefix"
	Suffix   Match = "suffix"
	OneOf    Match = "in"
)

func (m Match) valid() bool {
	switch m {
	case "", Equal, Contains, Prefix, Suffix, OneOf:
		return true
	}
	return false
}

// Scope receives a fresh table query. The table intersects the returned keys with
// its other scopes, so even OR predicates stay inside the resource boundary.
type Scope func(context.Context, Operation, *db.Query) (*db.Query, error)

// ForSubject passes the authenticated identity into a row scope and rejects guests.
func ForSubject(scope func(context.Context, access.Subject, Operation, *db.Query) (*db.Query, error)) Scope {
	return func(ctx context.Context, op Operation, q *db.Query) (*db.Query, error) {
		s := access.Current(ctx)
		if s == nil {
			return nil, errAuthRequired
		}
		return scope(ctx, *s, op, q)
	}
}

type Operation string

const (
	OpList   Operation = "list"
	OpDetail Operation = "detail"
	OpExport Operation = "export"
	OpCreate Operation = "create"
	OpUpdate Operation = "update"
	OpDelete Operation = "delete"
)

type Table struct {
	TableName  string
	Key        string // Defaults to id. Table operations use integer primary keys.
	Fields     map[string]Field
	Scope      Scope // Base row restriction.
	Narrow     Scope // Additional row restriction, e.g. from an authorization provider.
	AllowField func(context.Context, Operation, string) bool
	// AfterWrite runs with the caller's context after a successful write and any scope checks.
	AfterWrite func(context.Context, Operation, []int64) error
}

func (t Table) key() string {
	return cmp.Or(t.Key, "id")
}

func (f Field) column(name string) string {
	return cmp.Or(f.Column, name)
}

func (t Table) Validate() error {
	if !identifier.MatchString(t.TableName) || !identifier.MatchString(t.key()) {
		return fmt.Errorf("invalid table %q or integer key %q", t.TableName, t.key())
	}
	columns := make(map[string]bool, len(t.Fields))
	for _, name := range slices.Sorted(maps.Keys(t.Fields)) {
		f := t.Fields[name]
		col := f.column(name)
		if !identifier.MatchString(name) || !identifier.MatchString(col) || columns[col] {
			return fmt.Errorf("invalid or duplicate column %q for resource field %q", col, name)
		}
		if f.Write && col == t.key() {
			return fmt.Errorf("field %q grants writes to the primary key", name)
		}
		if !f.Filter.valid() {
			return fmt.Errorf("unknown filter %q for resource field %q", f.Filter, name)
		}
		columns[col] = true
	}
	return nil
}

func (t Table) allows(ctx context.Context, op Operation, name string) bool {
	f := t.Fields[name]
	allowed := f.Read
	if op == OpCreate || op == OpUpdate {
		allowed = f.Write
	}
	return allowed && (t.AllowField == nil || t.AllowField(ctx, op, name))
}

func (t Table) projection(ctx context.Context, op Operation, requested []string) ([]string, error) {
	names := requested
	if len(names) == 0 {
		names = slices.Sorted(maps.Keys(t.Fields))
	}
	cols := make([]string, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if !t.allows(ctx, op, name) {
			if len(requested) != 0 {
				return nil, fieldUnavailable(name)
			}
			continue
		}
		if !seen[name] {
			cols = append(cols, t.Fields[name].column(name)+" as "+name)
			seen[name] = true
		}
	}
	if len(cols) == 0 {
		return nil, errNoReadableFields
	}
	return cols, nil
}

func (t Table) writeValues(ctx context.Context, op Operation, input db.Values) (db.Values, error) {
	if len(input) == 0 {
		return nil, errFieldsRequired
	}
	values := make(db.Values, len(input))
	for _, name := range slices.Sorted(maps.Keys(input)) {
		f := t.Fields[name]
		if !t.allows(ctx, op, name) {
			return nil, fieldUnavailable(name)
		}
		values[f.column(name)] = input[name]
	}
	return values, nil
}
