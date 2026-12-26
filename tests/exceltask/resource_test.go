package exceltask_test

import (
	"context"
	"testing"

	"go.catchadmin.com/catchadmin/exceltask"
)

type twoWaySheet struct{ positionSheet }

func (twoWaySheet) Import(context.Context, row) error { return nil }

func TestResourceSelectsOnlyDeclaredActions(t *testing.T) {
	// positionSheet only implements QuerySheet, without an import callback.
	logs := exceltask.Resource("logs", positionSheet{}).Export().Async()
	if logs.Name != "logs" || len(logs.Actions) != 1 {
		t.Fatalf("export-only resource: %+v", logs)
	}
	export := logs.Actions[0]
	if export.Type != exceltask.TypeExport || export.Handle == nil || export.Template != nil || export.Task == nil {
		t.Fatalf("export: %+v", export)
	}

	base := exceltask.Resource("positions", twoWaySheet{})
	both := base.Import(positionFile).Export().Async()
	if len(both.Actions) != 2 || both.Actions[0].Task == nil || both.Actions[1].Task == nil {
		t.Fatalf("queued actions: %+v", both.Actions)
	}
	inline := base.Import(positionFile).Sync()
	if len(inline.Actions) != 1 {
		t.Fatalf("import-only resource: %+v", inline)
	}
	ingest := inline.Actions[0]
	if ingest.Type != exceltask.TypeImport || ingest.Template == nil || ingest.Handle == nil || ingest.Task != nil {
		t.Fatalf("sync import: %+v", ingest)
	}
}
