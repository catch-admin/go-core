package resource_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"testing"

	"go.catchadmin.com/catchadmin/api"
	"go.catchadmin.com/catchadmin/resource"
	"go.catchadmin.com/catchadmin/tests/testapp"
	"go.laravel.com/config"
	"go.laravel.com/db"
)

func TestResourceJSONKeepsTextDocumentsAndBinaryDistinct(t *testing.T) {
	table := noticeTable()
	table.Fields["file"] = resource.Field{Column: "payload", Read: true}
	data := []byte{0, 0xff, 42}
	ctx := committedResourceContext(t)
	const id int64 = 94021
	records := db.Table(table.TableName)
	const document = `{"visible":true}`
	values := db.Values{"id": id, "headline": "read types", "payload": data}
	column := "preferences"
	if db.From(ctx).Dialect() == db.SQLite {
		// b.JSON creates TEXT on SQLite. Check it alongside a column declared as JSON.
		if _, err := db.Exec(ctx, "ALTER TABLE resource_notices ADD COLUMN document JSON"); err != nil {
			t.Fatal(err)
		}
		column = "document"
		table.Fields["preferences"] = resource.Field{Read: true}
		values["preferences"] = document
	}
	table.Fields["settings"] = resource.Field{Column: column, Read: true}
	values[column] = db.NewJSON(map[string]bool{"visible": true})
	if err := records.Insert(ctx, values); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := records.WhereEq("id", id).Delete(ctx); err != nil {
			t.Error(err)
		}
	}()
	check := func(readCtx context.Context) error {
		row, err := table.Detail(readCtx, id)
		if err != nil {
			return err
		}
		if db.From(readCtx).Dialect() == db.SQLite && row["preferences"] != document {
			t.Fatalf("expected JSON text in preferences, got %T: %v", row["preferences"], row["preferences"])
		}
		var body struct {
			Data struct {
				Title    string
				Settings struct{ Visible bool }
				File     []byte
			}
		}
		if err := json.Unmarshal(api.OK(row).Body, &body, json.MatchCaseInsensitiveNames(true)); err != nil {
			return err
		}
		if body.Data.Title != "read types" || !body.Data.Settings.Visible || !bytes.Equal(body.Data.File, data) {
			t.Fatalf("transaction=%t: unexpected response %s", db.InTransaction(readCtx), api.OK(row).Body)
		}
		return nil
	}
	if err := check(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(ctx, check); err != nil {
		t.Fatal(err)
	}
}

func committedResourceContext(t *testing.T) context.Context {
	t.Helper()
	ctx := testapp.SharedDatabase(t, resourceOptions()).Context()
	conn, err := db.Open(db.Config{URL: config.From(ctx).Database.URL}, testapp.Drivers()...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn.Context(ctx)
}
