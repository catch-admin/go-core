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

func workbook(t *testing.T, rows ...[]any) *bytes.Buffer {
	t.Helper()
	book := excelize.NewFile()
	defer book.Close()
	for i, row := range rows {
		if err := book.SetSheetRow("Sheet1", fmt.Sprintf("A%d", i+1), &row); err != nil {
			t.Fatal(err)
		}
	}
	dst, err := book.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

type product struct {
	Code   string `excel:"编码"`
	Units  uint8  `excel:"数量"`
	Status state  `excel:"状态"`
}

func TestImportReorderedColumnsAndRetryFailedRows(t *testing.T) {
	src := workbook(t,
		[]any{"数量", "备注", "状态", "编码"},
		[]any{2, "", "启用", "0012"},
		[]any{nil, "忽略"},
		[]any{256, "", "禁用", "0013"},
		[]any{3, "", "启用", "0014"},
		[]any{4, "", "失效", "0015"},
		[]any{nil, "", "禁用", "0016"},
	)
	var saved []product
	save := func(_ context.Context, row product) error {
		if row.Code == "0014" {
			return fmt.Errorf("validate: %w", excel.Reject("编码已存在"))
		}
		saved = append(saved, row)
		return nil
	}
	var failures bytes.Buffer
	res, err := excel.Import(t.Context(), src, save, excel.WithFailures(&failures))
	if err != nil || res != (excel.Result{Total: 5, Succeeded: 2, Failed: 3}) {
		t.Fatalf("import: %+v, %v", res, err)
	}
	if !slices.Equal(saved, []product{{"0012", 2, 1}, {"0016", 0, 2}}) {
		t.Fatalf("saved: %+v", saved)
	}
	book, err := excelize.OpenReader(&failures)
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	sheet := book.GetSheetName(0)
	assertColumnFormats(t, book, sheet, map[string]int{"A": 49, "B": 0, "D": 0, "E": 0})
	rows, err := book.GetRows(sheet)
	if err != nil || len(rows) != 4 {
		t.Fatalf("failures: %v, %v", rows, err)
	}
	if !slices.Equal(rows[0], []string{"编码", "数量", "状态", "原行号", "失败原因"}) ||
		!slices.Equal(rows[1], []string{"0013", "256", "禁用", "4", "数量超出允许的数值范围"}) ||
		!slices.Equal(rows[2], []string{"0014", "3", "启用", "5", "编码已存在"}) ||
		rows[3][4] != "状态：必须是启用或禁用" {
		t.Fatalf("failures: %v", rows)
	}

	for cell, value := range map[string]string{"B2": "6", "A3": "0017", "C4": "启用"} {
		if err := book.SetCellStr(sheet, cell, value); err != nil {
			t.Fatal(err)
		}
	}
	fixed, err := book.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	res, err = excel.Import(t.Context(), fixed, save)
	want := []product{{"0013", 6, 2}, {"0017", 3, 1}, {"0015", 4, 1}}
	if err != nil || res.Succeeded != 3 || !slices.Equal(saved[2:], want) {
		t.Fatalf("retry: %+v, %v, saved: %v", res, err, saved)
	}
}

func TestImportChecksHeadersBeforeSaving(t *testing.T) {
	for _, headers := range [][]any{{}, {"编码", "数量"}, {"编码", "数量", "编码", "状态"}} {
		src := workbook(t, headers, []any{"001", 1, "启用"})
		res, err := excel.Import(t.Context(), src, func(context.Context, product) error {
			t.Fatal("called save with invalid headers")
			return nil
		})
		if err == nil || res != (excel.Result{}) {
			t.Fatalf("headers: %v, result: %+v, %v", headers, res, err)
		}
	}
}

func TestImportStopsOnSaveError(t *testing.T) {
	src := workbook(t, []any{"编码", "数量", "状态"}, []any{"001"}, []any{"002"}, []any{"003"})
	stop := errors.New("storage offline")
	var calls int
	res, err := excel.Import(t.Context(), src, func(_ context.Context, row product) error {
		calls++
		if row.Code == "002" {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || calls != 2 || res != (excel.Result{Total: 1, Succeeded: 1}) {
		t.Fatalf("calls: %d, result: %+v, %v", calls, res, err)
	}
}

func TestImportNamedSheetAndRetryWithSameOptions(t *testing.T) {
	book := excelize.NewFile()
	defer book.Close()
	if _, err := book.NewSheet("产品"); err != nil {
		t.Fatal(err)
	}
	for cell, value := range map[string]string{"A1": "序号", "B1": "名称", "A2": "3", "B2": "雨伞"} {
		if err := book.SetCellStr("产品", cell, value); err != nil {
			t.Fatal(err)
		}
	}
	src, err := book.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	opt := excel.WithSheetName("产品")
	var bad bytes.Buffer
	res, err := excel.Import(t.Context(), src, func(context.Context, item) error {
		return excel.Reject("库存不足")
	}, opt, excel.WithFailures(&bad))
	if err != nil || res.Failed != 1 {
		t.Fatalf("import: %+v, %v", res, err)
	}
	res, err = excel.Import(t.Context(), &bad, func(_ context.Context, row item) error {
		if row.ID != 3 || row.Label != "雨伞" {
			t.Fatalf("retry: %+v", row)
		}
		return nil
	}, opt)
	if err != nil || res.Succeeded != 1 {
		t.Fatalf("retry: %+v, %v", res, err)
	}
}

func TestCancelImportBetweenRows(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	src := workbook(t, []any{"序号", "名称"}, []any{1, "A"}, []any{2, "B"})
	res, err := excel.Import(ctx, src, func(context.Context, item) error {
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || res != (excel.Result{Total: 1, Succeeded: 1}) {
		t.Fatalf("cancel: %+v, %v", res, err)
	}
}

func TestImportStopsOnJoinedRejectionAndSystemError(t *testing.T) {
	src := workbook(t, []any{"序号", "名称"}, []any{1, "A"}, []any{2, "B"}, []any{3, "C"})
	rollback := errors.New("rollback failed")
	var calls int
	res, err := excel.Import(t.Context(), src, func(_ context.Context, row item) error {
		calls++
		if row.ID == 2 {
			return fmt.Errorf("save: %w", errors.Join(excel.Reject("名称重复"), rollback))
		}
		return nil
	})
	if !errors.Is(err, rollback) || calls != 2 || res != (excel.Result{Total: 1, Succeeded: 1}) {
		t.Fatalf("calls: %d, result: %+v, %v", calls, res, err)
	}
}

func TestImportTreatsUncachedFormulasAsBlank(t *testing.T) {
	type order struct {
		Code  string `excel:"编号"`
		Count *int   `excel:"数量"`
	}
	book := excelize.NewFile()
	defer book.Close()
	sheet := "订单"
	if _, err := book.NewSheet(sheet); err != nil {
		t.Fatal(err)
	}
	for cell, value := range map[string]any{
		"A1": "编号", "B1": "数量", "C1": "忽略",
		"A2": "无缓存", "A3": "有缓存", "B3": 12,
		"A4": "缓存为零", "B4": 0, "A5": "空白", "A7": "普通文本",
	} {
		if err := book.SetCellValue(sheet, cell, value); err != nil {
			t.Fatal(err)
		}
	}
	for cell, formula := range map[string]string{
		"B2": "=3*4", "B3": "=3*4", "B4": "=3-3", "C5": "=1+2", "B6": "=2+4",
	} {
		if err := book.SetCellFormula(sheet, cell, formula); err != nil {
			t.Fatal(err)
		}
	}
	src, err := book.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	var saved []order
	res, err := excel.Import(t.Context(), src, func(_ context.Context, row order) error {
		saved = append(saved, row)
		return nil
	}, excel.WithSheetName(sheet))
	// Row 6 contains only an uncached formula, so the entire row is blank.
	if err != nil || res != (excel.Result{Total: 5, Succeeded: 5}) ||
		len(saved) != 5 || saved[0].Code != "无缓存" || saved[0].Count != nil ||
		saved[1].Code != "有缓存" || saved[1].Count == nil || *saved[1].Count != 12 ||
		saved[2].Count == nil || *saved[2].Count != 0 || saved[3].Count != nil || saved[4].Code != "普通文本" {
		t.Fatalf("saved: %+v, result: %+v, %v", saved, res, err)
	}
}

func TestImportReportsAllConversionErrorsInColumnOrder(t *testing.T) {
	type entry struct {
		Sort    int32 `excel:"排序"`
		Visible bool  `excel:"显示"`
		Status  state `excel:"状态"`
	}
	src := workbook(t, []any{"状态", "显示", "排序"},
		[]any{"未知", "否", "错"},
		[]any{"启用", "TRUE", 1},
	)
	var failures bytes.Buffer
	var saved []entry
	res, err := excel.Import(t.Context(), src, func(_ context.Context, row entry) error {
		saved = append(saved, row)
		return nil
	}, excel.WithFailures(&failures))
	if err != nil || res != (excel.Result{Total: 2, Succeeded: 1, Failed: 1}) ||
		!slices.Equal(saved, []entry{{1, true, 1}}) {
		t.Fatalf("result: %+v, saved: %+v, %v", res, saved, err)
	}
	book, err := excelize.OpenReader(&failures)
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	rows, err := book.GetRows("Sheet1")
	want := []string{"错", "否", "未知", "2", "排序应为整数；显示请填写 TRUE、FALSE、1 或 0；状态：必须是启用或禁用"}
	if err != nil || len(rows) != 2 || !slices.Equal(rows[1], want) {
		t.Fatalf("failures: %v, %v", rows, err)
	}
}

func TestFormulaPlaceholderInOrdinaryText(t *testing.T) {
	const name = "【请填写公式结果】"
	src := workbook(t, []any{"序号", "名称"}, []any{1, name})
	var saved item
	res, err := excel.Import(t.Context(), src, func(_ context.Context, row item) error {
		saved = row
		return nil
	})
	if err != nil || res.Succeeded != 1 || saved.Label != name {
		t.Fatalf("result: %+v, saved: %+v, %v", res, saved, err)
	}
}

func TestFailureMetadataAvoidsBusinessHeaders(t *testing.T) {
	type entry struct {
		Line   int    `excel:"原行号"`
		Reason string `excel:"失败原因"`
		Other  string `excel:"失败原因（2）"`
	}
	src := workbook(t, []any{"原行号", "失败原因", "失败原因（2）"}, []any{9, "库存不足", "缺货"})
	var failures bytes.Buffer
	res, err := excel.Import(t.Context(), src, func(context.Context, entry) error {
		return excel.Reject("需确认")
	}, excel.WithFailures(&failures))
	if err != nil || res.Failed != 1 {
		t.Fatalf("result: %+v, %v", res, err)
	}
	bad, err := excelize.OpenReader(bytes.NewReader(failures.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer bad.Close()
	rows, err := bad.GetRows("Sheet1")
	want := []string{"原行号", "失败原因", "失败原因（2）", "原行号（2）", "失败原因（3）"}
	if err != nil || len(rows) != 2 || !slices.Equal(rows[0], want) {
		t.Fatalf("correction file: %v, %v", rows, err)
	}
	var got entry
	res, err = excel.Import(t.Context(), &failures, func(_ context.Context, row entry) error {
		got = row
		return nil
	})
	if err != nil || res.Succeeded != 1 || got != (entry{9, "库存不足", "缺货"}) {
		t.Fatalf("retry: %+v, %+v, %v", got, res, err)
	}
}

func BenchmarkImportSparseSheet(b *testing.B) {
	type entry struct {
		ID   int    `excel:"序号"`
		Code string `excel:"编码"`
		Name string `excel:"名称"`
	}
	const count = 50000
	rows := make([]entry, count)
	for i := range rows {
		rows[i] = entry{ID: i + 1, Name: "示例岗位"}
	}
	var src bytes.Buffer
	if _, err := excel.Export(b.Context(), &src, rows); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		res, err := excel.Import(b.Context(), bytes.NewReader(src.Bytes()), func(context.Context, entry) error {
			return nil
		})
		if err != nil || res.Succeeded != count {
			b.Fatalf("result: %+v, %v", res, err)
		}
	}
}

func TestUncachedFormulaInLargeSparseSheet(t *testing.T) {
	book := excelize.NewFile()
	defer book.Close()
	stream, err := book.NewStreamWriter("Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.SetRow("A1", []any{"序号", "名称", "未映射列"}); err != nil {
		t.Fatal(err)
	}
	// Cross Excelize's XML spill threshold without generating millions of rows.
	padding := strings.Repeat("x", 32000)
	const count = excelize.StreamChunkSize/32000 + 1
	for i := 0; i < count; i++ {
		if err := stream.SetRow(fmt.Sprintf("A%d", i+2), []any{i + 1, nil, padding}); err != nil {
			t.Fatal(err)
		}
	}
	if err := stream.SetRow("A1000", []any{excelize.Cell{Formula: "3*4"}}); err != nil {
		t.Fatal(err)
	}
	if err := stream.Flush(); err != nil {
		t.Fatal(err)
	}
	src, err := book.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	for name, input := range map[string]io.Reader{
		"stream":   src,
		"seekable": bytes.NewReader(src.Bytes()),
	} {
		t.Run(name, func(t *testing.T) {
			res, err := excel.Import(t.Context(), input, func(_ context.Context, row item) error {
				if row.ID == 0 {
					t.Fatal("uncached formula reached save")
				}
				return nil
			})
			if err != nil || res != (excel.Result{Total: count, Succeeded: count}) {
				t.Fatalf("import: %+v, %v", res, err)
			}
		})
	}
}
