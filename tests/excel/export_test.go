package excel_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
	"go.catchadmin.com/catchadmin/excel"
)

type item struct {
	ID    int    `excel:"序号"`
	Label string `excel:"名称"`
}

func itemRow(n int) item {
	return item{ID: n, Label: fmt.Sprintf("项目%05d", n)}
}

func TestExportBatchesRoundTrip(t *testing.T) {
	const total = 10003
	batches := func(yield func([]int, error) bool) {
		for start := 1; start <= total; start += 2500 {
			batch := make([]int, min(2500, total-start+1))
			for i := range batch {
				batch[i] = start + i
			}
			if !yield(batch, nil) {
				return
			}
		}
	}
	var dst bytes.Buffer
	var progress []int
	report := excel.WithProgress(func(r excel.Result) {
		progress = append(progress, r.Total)
	})
	res, err := excel.ExportBatches(t.Context(), &dst, batches, itemRow, report)
	if err != nil || res != (excel.Result{Total: total, Succeeded: total}) ||
		!slices.Equal(progress, []int{2500, 5000, 7500, 10000, total}) {
		t.Fatalf("export: %+v, progress: %v, %v", res, progress, err)
	}

	progress = nil
	n := 0
	res, err = excel.Import(t.Context(), &dst, func(_ context.Context, got item) error {
		n++
		if got != itemRow(n) {
			t.Fatalf("row %d: %+v", n, got)
		}
		return nil
	}, report)
	if err != nil || n != total || res.Succeeded != total ||
		!slices.Equal(progress, []int{1000, 2000, 3000, 4000, 5000, 6000, 7000, 8000, 9000, 10000, total}) {
		t.Fatalf("import: %+v, progress: %v, %v", res, progress, err)
	}
}

func TestEmptyExportIncludesHeaders(t *testing.T) {
	var dst bytes.Buffer
	res, err := excel.Export(t.Context(), &dst, []item{}, excel.WithSheetName("清单"))
	if err != nil || res != (excel.Result{}) {
		t.Fatalf("export: %+v, %v", res, err)
	}
	book, err := excelize.OpenReader(&dst)
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	rows, err := book.GetRows("清单")
	if err != nil || len(rows) != 1 || !slices.Equal(rows[0], []string{"序号", "名称"}) {
		t.Fatalf("rows: %v, %v", rows, err)
	}
}

func TestExportStopsOnSourceErrorOrCancellation(t *testing.T) {
	stop := errors.New("query failed")
	batches := func(yield func([]int, error) bool) {
		if yield([]int{1, 2}, nil) {
			yield(nil, stop)
		}
	}
	var dst bytes.Buffer
	res, err := excel.ExportBatches(t.Context(), &dst, batches, itemRow)
	if !errors.Is(err, stop) || res.Succeeded != 2 || dst.Len() != 0 {
		t.Fatalf("query failure: %+v, %v, bytes: %d", res, err, dst.Len())
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	res, err = excel.ExportBatches(ctx, &dst, batches, itemRow,
		excel.WithProgress(func(excel.Result) { cancel() }))
	if !errors.Is(err, context.Canceled) || res.Succeeded != 2 || dst.Len() != 0 {
		t.Fatalf("cancellation: %+v, %v, bytes: %d", res, err, dst.Len())
	}
}

func TestExportTextConversionErrorIdentifiesCell(t *testing.T) {
	_, err := excel.Export(t.Context(), io.Discard, []product{{Code: "123", Status: 4}})
	if err == nil || !strings.Contains(err.Error(), "row 2") || !strings.Contains(err.Error(), "状态") {
		t.Fatalf("error: %v", err)
	}
}

type brokenWriter struct{ err error }

func (w brokenWriter) Write([]byte) (int, error) { return 0, w.err }

func TestDestinationError(t *testing.T) {
	dst := brokenWriter{errors.New("disk full")}
	if _, err := excel.Export(t.Context(), dst, []item{itemRow(1)}); !errors.Is(err, dst.err) {
		t.Fatalf("export: %v", err)
	}
	src := workbook(t, []any{"序号", "名称"}, []any{"bad", "测试"})
	res, err := excel.Import(t.Context(), src, func(context.Context, item) error {
		t.Fatal("invalid row reached save")
		return nil
	}, excel.WithFailures(dst))
	if !errors.Is(err, dst.err) || res.Failed != 1 {
		t.Fatalf("failure report: %+v, %v", res, err)
	}
}

func TestExportCellTextLimit(t *testing.T) {
	for _, prefix := range []string{strings.Repeat("a", 32767), strings.Repeat("文", 32767), strings.Repeat("🌎", 16383) + "A"} {
		var dst bytes.Buffer
		if _, err := excel.Export(t.Context(), &dst, []item{{1, prefix}}); err != nil {
			t.Fatal(err)
		}
		var got string
		_, err := excel.Import(t.Context(), &dst, func(_ context.Context, row item) error {
			got = row.Label
			return nil
		})
		if err != nil || got != prefix {
			t.Fatalf("boundary: got %d of %d bytes, %v", len(got), len(prefix), err)
		}
		dst.Reset()
		res, err := excel.Export(t.Context(), &dst, []item{{1, "OK"}, {2, prefix + "字"}})
		if err == nil || !strings.Contains(err.Error(), "row 3") || !strings.Contains(err.Error(), "名称") ||
			res.Succeeded != 1 || dst.Len() != 0 {
			t.Fatalf("overlong cell: %+v, %v, bytes: %d", res, err, dst.Len())
		}
	}
}

func TestBatchesAndFailuresRejectOverlongText(t *testing.T) {
	long := strings.Repeat("🌎", 16384)
	batches := func(yield func([]int, error) bool) { yield([]int{1}, nil) }
	_, err := excel.ExportBatches(t.Context(), io.Discard, batches, func(id int) item {
		return item{id, long}
	})
	if err == nil || !strings.Contains(err.Error(), "名称") {
		t.Fatalf("export batch: %v", err)
	}
	src := workbook(t, []any{"序号", "名称"}, []any{1, "A"})
	_, err = excel.Import(t.Context(), src, func(context.Context, item) error {
		return excel.Reject(long)
	}, excel.WithFailures(io.Discard))
	if err == nil || !strings.Contains(err.Error(), "失败原因") {
		t.Fatalf("failure report: %v", err)
	}
}
