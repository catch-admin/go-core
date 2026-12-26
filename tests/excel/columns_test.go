package excel_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
	"go.catchadmin.com/catchadmin/excel"
)

type state uint8

func (s state) MarshalText() ([]byte, error) {
	switch s {
	case 1:
		return []byte("启用"), nil
	case 2:
		return []byte("禁用"), nil
	}
	return nil, errors.New("未知状态")
}

func (s *state) UnmarshalText(text []byte) error {
	switch string(text) {
	case "启用":
		*s = 1
	case "禁用":
		*s = 2
	default:
		return errors.New("必须是启用或禁用")
	}
	return nil
}

func TestRoundTripTaggedFields(t *testing.T) {
	type entry struct {
		Code     string    `excel:"编码"`
		Count    int32     `excel:"数量"`
		Price    float64   `excel:"单价"`
		Listed   bool      `excel:"上架"`
		Status   state     `excel:"状态"`
		At       time.Time `excel:"时间"`
		Discount *uint8    `excel:"折扣"`
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	discount := uint8(0)
	input := []entry{
		{"0012", -5, 1.25, true, 1, at, &discount},
		{"=A2", 0, 0, false, 2, at, nil},
	}

	var dst bytes.Buffer
	res, err := excel.Export(t.Context(), &dst, input, excel.WithSheetName("商品"))
	if err != nil || res != (excel.Result{Total: 2, Succeeded: 2}) {
		t.Fatalf("export: %+v, %v", res, err)
	}
	book, err := excelize.OpenReader(bytes.NewReader(dst.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	if value, err := book.GetCellValue("商品", "E2"); err != nil || value != "启用" {
		t.Fatalf("state: %q, %v", value, err)
	}
	if formula, err := book.GetCellFormula("商品", "A3"); err != nil || formula != "" {
		t.Fatalf("formula: %q, %v", formula, err)
	}

	var got []entry
	var failures bytes.Buffer
	res, err = excel.Import(t.Context(), &dst, func(_ context.Context, row entry) error {
		got = append(got, row)
		return nil
	}, excel.WithSheetName("商品"), excel.WithFailures(&failures))
	if err != nil || res.Succeeded != 2 || failures.Len() != 0 || !reflect.DeepEqual(got, input) {
		t.Fatalf("import: %+v, %v, rows: %+v, failures: %d bytes", res, err, got, failures.Len())
	}
}

func TestImportTrimsOnlyNumericAndBooleanFields(t *testing.T) {
	type entry struct {
		Code   string  `excel:"编码"`
		Sort   int     `excel:"排序"`
		Count  *uint   `excel:"数量"`
		Rate   float64 `excel:"比率"`
		Active *bool   `excel:"启用"`
	}
	src := workbook(t, []any{"编码", "排序", "数量", "比率", "启用"},
		[]any{" 001 ", "  ", "\t", "　", " "},
		[]any{"  ", " 2 ", " 0 ", " 0.5 ", " FALSE "},
		[]any{" ", " ", " ", " ", " "},
	)
	var saved []entry
	res, err := excel.Import(t.Context(), src, func(_ context.Context, row entry) error {
		saved = append(saved, row)
		return nil
	})
	count, active := uint(0), false
	want := []entry{{Code: " 001 "}, {"  ", 2, &count, 0.5, &active}}
	if err != nil || res != (excel.Result{Total: 2, Succeeded: 2}) || !reflect.DeepEqual(saved, want) {
		t.Fatalf("result: %+v, saved: %+v, %v", res, saved, err)
	}
}

func TestInvalidColumns(t *testing.T) {
	if err := excel.Template[string](io.Discard); err == nil {
		t.Fatal("accepted a non-struct row")
	}
	if err := excel.Template[struct{}](io.Discard); err == nil {
		t.Fatal("accepted a row without columns")
	}
	type invalid struct {
		Values []string `excel:"列表"`
	}
	if _, err := excel.Export(t.Context(), io.Discard, []invalid{}); err == nil {
		t.Fatal("accepted a slice field")
	}
}

func TestLongIntegersKeepEveryDigit(t *testing.T) {
	type identity struct {
		ID  uint64 `excel:"ID"`
		Ref int64  `excel:"引用"`
	}
	want := identity{18446744073709551615, -9223372036854775808}
	var dst bytes.Buffer
	if _, err := excel.Export(t.Context(), &dst, []identity{want}); err != nil {
		t.Fatal(err)
	}
	var got identity
	res, err := excel.Import(t.Context(), &dst, func(_ context.Context, id identity) error {
		got = id
		return nil
	})
	if err != nil || res.Succeeded != 1 || got != want {
		t.Fatalf("import: %+v, %v, got: %+v", res, err, got)
	}
}

func TestImportExactIntegers(t *testing.T) {
	type line struct {
		Sort int8   `excel:"排序"`
		ID   uint64 `excel:"编号"`
	}
	src := workbook(t, []any{"排序", "编号"},
		[]any{"12.0", "1.2E+1"},
		[]any{"-1280e-1", "1.8446744073709551615e19"},
		[]any{"12.5", 1},
		[]any{"1.28e2", 1},
		[]any{1, "18446744073709551616.0"},
		[]any{1, "9007199254740993.00000000000001"},
		[]any{1, "-1.0"},
	)
	var saved []line
	res, err := excel.Import(t.Context(), src, func(_ context.Context, row line) error {
		saved = append(saved, row)
		return nil
	})
	want := []line{{12, 12}, {-128, 18446744073709551615}}
	if err != nil || res != (excel.Result{Total: 7, Succeeded: 2, Failed: 5}) || !reflect.DeepEqual(saved, want) {
		t.Fatalf("result: %+v, saved: %+v, %v", res, saved, err)
	}
}

func TestImportTextAndFontStylesKeepRawValues(t *testing.T) {
	type line struct {
		Code string `excel:"编码"`
	}
	var dst bytes.Buffer
	if err := excel.Template[line](&dst); err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(&dst)
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	bold, err := book.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := book.SetCellStyle("Sheet1", "A1", "A1", bold); err != nil {
		t.Fatal(err)
	}
	if err := book.SetCellBool("Sheet1", "A2", true); err != nil {
		t.Fatal(err)
	}
	src, err := book.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	var got line
	res, err := excel.Import(t.Context(), src, func(_ context.Context, row line) error {
		got = row
		return nil
	})
	if err != nil || res.Succeeded != 1 || got.Code != "1" {
		t.Fatalf("result: %+v, code: %q, %v", res, got.Code, err)
	}
}

func TestImportRejectsNonFiniteFloats(t *testing.T) {
	type line struct {
		Price float64  `excel:"单价"`
		Rate  *float32 `excel:"折扣"`
	}
	src := workbook(t, []any{"单价", "折扣"},
		[]any{"NaN", 1}, []any{2, "+Inf"}, []any{" -Infinity ", 0},
		[]any{12.5, 0.25})
	var failures bytes.Buffer
	var saved []line
	res, err := excel.Import(t.Context(), src, func(_ context.Context, row line) error {
		saved = append(saved, row)
		return nil
	}, excel.WithFailures(&failures))
	if err != nil || res != (excel.Result{Total: 4, Succeeded: 1, Failed: 3}) ||
		len(saved) != 1 || saved[0].Price != 12.5 || saved[0].Rate == nil || *saved[0].Rate != 0.25 {
		t.Fatalf("result: %+v, saved: %+v, %v", res, saved, err)
	}
	bad, err := excelize.OpenReader(&failures)
	if err != nil {
		t.Fatal(err)
	}
	defer bad.Close()
	rows, err := bad.GetRows("Sheet1")
	if err != nil || len(rows) != 4 || rows[1][0] != "NaN" || rows[2][1] != "+Inf" ||
		!strings.Contains(rows[1][3], "单价") || !strings.Contains(rows[2][3], "折扣") {
		t.Fatalf("failures: %v, %v", rows, err)
	}
}

func TestImportUsesStoredNumbersAndKeepsTextCodes(t *testing.T) {
	type line struct {
		Code  string  `excel:"编码"`
		Price float64 `excel:"单价"`
		Rate  float64 `excel:"折扣"`
		Units int     `excel:"数量"`
	}
	book := excelize.NewFile()
	defer book.Close()
	for cell, row := range map[string][]any{
		"A1": {"编码", "单价", "折扣", "数量"},
		"A2": {"00123", 1234.567, 0.12, 1234},
		"A3": {"00456", 1234.567, 0.12, 4.7},
		"A4": {789, 9.125, 0.25, 1},
	} {
		if err := book.SetSheetRow("Sheet1", cell, &row); err != nil {
			t.Fatal(err)
		}
	}
	for cell, format := range map[string]int{"B2": 2, "C2": 10, "D2": 3, "D3": 1} {
		style, err := book.NewStyle(&excelize.Style{NumFmt: format})
		if err != nil {
			t.Fatal(err)
		}
		if err := book.SetCellStyle("Sheet1", cell, cell, style); err != nil {
			t.Fatal(err)
		}
	}
	mask := "00000"
	style, err := book.NewStyle(&excelize.Style{CustomNumFmt: &mask})
	if err != nil {
		t.Fatal(err)
	}
	if err := book.SetCellStyle("Sheet1", "A4", "A4", style); err != nil {
		t.Fatal(err)
	}
	src, err := book.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	var saved []line
	var failures bytes.Buffer
	res, err := excel.Import(t.Context(), src, func(_ context.Context, row line) error {
		saved = append(saved, row)
		return nil
	}, excel.WithFailures(&failures))
	want := []line{{"00123", 1234.567, 0.12, 1234}, {"00789", 9.125, 0.25, 1}}
	if err != nil || res.Failed != 1 || !reflect.DeepEqual(saved, want) {
		t.Fatalf("saved: %v, result: %+v, %v", saved, res, err)
	}
	bad, err := excelize.OpenReader(&failures)
	if err != nil {
		t.Fatal(err)
	}
	defer bad.Close()
	if got, err := bad.GetCellValue("Sheet1", "D2"); err != nil || got != "4.7" {
		t.Fatalf("rejected quantity: %q, %v", got, err)
	}
}
