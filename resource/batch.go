package resource

import (
	"context"
	"slices"

	"go.laravel.com/db"
)

// Create returns the inserted key even when AfterWrite returns an error.
func (t Table) Create(ctx context.Context, input db.Values) (int64, error) {
	writer := db.Writer(ctx)
	if _, err := t.scoped(writer, OpCreate); err != nil {
		return 0, err
	}
	values, err := t.writeValues(writer, OpCreate, input)
	if err != nil {
		return 0, err
	}

	var id int64
	if t.hasScope() {
		id, err = db.TransactionValue(ctx, func(tx context.Context) (int64, error) {
			id, err := t.insert(tx, values)
			if err != nil {
				return 0, err
			}
			return id, t.checkScope(tx, OpCreate, []int64{id})
		})
	} else {
		id, err = t.insert(ctx, values)
	}
	if err == nil && t.AfterWrite != nil {
		err = t.AfterWrite(ctx, OpCreate, []int64{id})
	}
	return id, err
}

func (t Table) insert(ctx context.Context, values db.Values) (int64, error) {
	table := db.Table(t.TableName)
	// PostgreSQL's InsertGetID always requests the literal "id" column.
	if key := t.key(); key != "id" && db.From(ctx).Dialect() == db.Postgres {
		return table.Select(key).InsertReturning[int64](ctx, values)
	}
	return table.InsertGetID(ctx, values)
}

func (t Table) Update(ctx context.Context, ids []int64, input db.Values) error {
	return t.batch(ctx, OpUpdate, ids, func(ctx context.Context, records *db.Query) (int64, error) {
		values, err := t.writeValues(ctx, OpUpdate, input)
		if err != nil {
			return 0, err
		}
		return records.Update(ctx, values)
	})
}

func (t Table) Delete(ctx context.Context, ids []int64) error {
	return t.batch(ctx, OpDelete, ids, func(ctx context.Context, records *db.Query) (int64, error) {
		return records.Delete(ctx)
	})
}

func (t Table) batch(ctx context.Context, op Operation, ids []int64, write func(context.Context, *db.Query) (int64, error)) error {
	if len(ids) == 0 {
		return errRecordsRequired
	}
	keys := slices.Clone(ids)
	slices.Sort(keys)
	keys = slices.Compact(keys)
	recheck := op == OpUpdate && t.hasScope()
	apply := func(ctx context.Context) error {
		scope, err := t.scoped(ctx, op)
		if err != nil {
			return err
		}
		records := scope.WhereIn(t.key(), keys)
		if t.hasScope() {
			// A DISTINCT derived table lets MySQL recheck the scope while modifying its source table.
			eligible := db.TableSub(records.Reselect(t.key()).Distinct(), "eligible").Select(t.key())
			records = db.Table(t.TableName).WhereIn(t.key(), eligible)
		}
		affected, err := write(ctx, records)
		if err != nil {
			return err
		}
		if affected != int64(len(keys)) {
			return errRecordsUnavailable
		}
		if recheck {
			return t.checkScope(ctx, op, keys)
		}
		return nil
	}

	var err error
	if len(keys) > 1 || recheck {
		err = db.Transaction(ctx, apply)
	} else {
		err = apply(db.Writer(ctx))
	}
	if err == nil && t.AfterWrite != nil {
		err = t.AfterWrite(ctx, op, keys)
	}
	return err
}

func (t Table) hasScope() bool {
	return t.Scope != nil || t.Narrow != nil
}

func (t Table) checkScope(ctx context.Context, op Operation, ids []int64) error {
	scope, err := t.scoped(ctx, op)
	if err != nil {
		return err
	}
	visible, err := scope.WhereIn(t.key(), ids).Count(ctx)
	if err != nil {
		return err
	}
	if visible != len(ids) {
		if op == OpCreate {
			return errCreateOutsideScope
		}
		return errUpdateOutsideScope
	}
	return nil
}
