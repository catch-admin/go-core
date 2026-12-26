package resource_test

import (
	"bytes"
	"encoding/json/v2"
	"testing"

	"go.catchadmin.com/catchadmin/api"
	"go.catchadmin.com/catchadmin/resource"
	"go.catchadmin.com/catchadmin/tests/testapp"
	"go.laravel.com/config"
	"go.laravel.com/db"
)

func TestResourceJSONKeepsTextDocumentsAndBinaryDistinct(t *testing.T) {
	table, tx := notices(t)
	table.Fields["settings"] = resource.Field{Column: "preferences", Read: true}
	table.Fields["file"] = resource.Field{Column: "payload", Read: true}
	data := []byte{0, 0xff, 42}
	conn, err := db.Open(db.Config{URL: config.From(tx).Database.URL}, testapp.Drivers()...)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := conn.Context(t.Context())
	const id int64 = 94021
	records := db.Table(table.TableName)
	if err := records.Insert(ctx, db.Values{
		"id": id, "headline": "read types", "preferences": db.NewJSON(map[string]bool{"visible": true}), "payload": data,
	}); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := records.WhereEq("id", id).Delete(ctx); err != nil {
			t.Error(err)
		}
	}()
	// MySQL's test transaction can already have a read snapshot. Give it its own fixture.
	if _, err := records.WhereEq("id", 11).Update(tx, db.Values{
		"headline": "read types", "preferences": db.NewJSON(map[string]bool{"visible": true}), "payload": data,
	}); err != nil {
		t.Fatal(err)
	}
	for _, inTransaction := range []bool{false, true} {
		readCtx, key := ctx, id
		if inTransaction {
			readCtx, key = tx, 11
		}
		row, err := table.Detail(readCtx, key)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Data struct {
				Title    string
				Settings struct{ Visible bool }
				File     []byte
			}
		}
		if err := json.Unmarshal(api.OK(row).Body, &body, json.MatchCaseInsensitiveNames(true)); err != nil {
			t.Fatal(err)
		}
		if body.Data.Title != "read types" || !body.Data.Settings.Visible || !bytes.Equal(body.Data.File, data) {
			t.Fatalf("transaction=%t: unexpected response %s", inTransaction, api.OK(row).Body)
		}
	}
}
