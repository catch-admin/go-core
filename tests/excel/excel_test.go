package excel_test

import (
	"bytes"
	"slices"
	"testing"

	"github.com/xuri/excelize/v2"
	"go.catchadmin.com/catchadmin/excel"
)

func TestTemplateWritesOnlyDeclaredHeadersInOrder(t *testing.T) {
	type position struct {
		ID     int64
		Name   string `excel:"岗位名称"`
		Hidden string `excel:"-"`
		Code   string `excel:"岗位编码"`
	}

	var dst bytes.Buffer
	if err := excel.Template[position](&dst); err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(&dst)
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	rows, err := book.GetRows(book.GetSheetName(0))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || !slices.Equal(rows[0], []string{"岗位名称", "岗位编码"}) {
		t.Fatalf("template rows: %v", rows)
	}
}

func TestTemplateFormatsOnlyStringColumnsAsText(t *testing.T) {
	type entry struct {
		ID    int64
		Code  string  `excel:"编码"`
		Sort  int32   `excel:"排序"`
		Phone *string `excel:"手机"`
	}
	var dst bytes.Buffer
	if err := excel.Template[entry](&dst, excel.WithSheetName("用户")); err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(&dst)
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	assertColumnFormats(t, book, "用户", map[string]int{"A": 49, "B": 0, "C": 49})
}

func assertColumnFormats(t *testing.T, book *excelize.File, sheet string, formats map[string]int) {
	t.Helper()
	for col, want := range formats {
		id, err := book.GetColStyle(sheet, col)
		if err != nil {
			t.Fatal(err)
		}
		style, err := book.GetStyle(id)
		if err != nil {
			t.Fatal(err)
		}
		if style.NumFmt != want {
			t.Errorf("%s: format %d, want %d", col, style.NumFmt, want)
		}
	}
}

func TestTemplateRejectsDuplicateHeadersBeforeWriting(t *testing.T) {
	type duplicate struct {
		Name string `excel:"名称"`
		Code string `excel:"名称"`
	}

	var dst bytes.Buffer
	if err := excel.Template[duplicate](&dst); err == nil || dst.Len() != 0 {
		t.Fatalf("got %d bytes and error %v", dst.Len(), err)
	}
}

func TestTemplateChecksImportTypesBeforeWriting(t *testing.T) {
	type invalid struct {
		Tags []string `excel:"标签"`
	}
	var dst bytes.Buffer
	if err := excel.Template[invalid](&dst); err == nil || dst.Len() != 0 {
		t.Fatalf("unsupported import type: got %d bytes and error %v", dst.Len(), err)
	}
}
