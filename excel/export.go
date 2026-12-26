// Package excel reads and writes XLSX workbooks using tagged Go structs.
package excel

import (
	"context"
	"fmt"
	"io"
	"iter"
	"reflect"
	"slices"
	"strconv"
	"unicode/utf16"

	"github.com/xuri/excelize/v2"
)

// Template writes the headers of R and formats string columns as text.
func Template[R any](dst io.Writer, opts ...Option) error {
	cols, err := columnsFor[R](importMode)
	if err != nil {
		return err
	}
	var sheet sheetWriter
	defer sheet.close()
	if err := sheet.openInput(configure(opts).sheet, cols); err != nil {
		return err
	}
	return sheet.save(dst)
}

// Export writes a slice in declaration order. An empty slice still produces headers.
func Export[R any](ctx context.Context, dst io.Writer, rows []R, opts ...Option) (Result, error) {
	batches := func(yield func([]R, error) bool) {
		for batch := range slices.Chunk(rows, batchSize) {
			if !yield(batch, nil) {
				return
			}
		}
	}
	return ExportBatches(ctx, dst, batches, func(row R) R { return row }, opts...)
}

// ExportBatches maps one source record at a time to a tagged spreadsheet row.
// Counts describe rows processed. Only a nil error means the workbook was saved.
func ExportBatches[M, R any](ctx context.Context, dst io.Writer, batches iter.Seq2[[]M, error],
	row func(M) R, opts ...Option,
) (Result, error) {
	var result Result
	if err := ctx.Err(); err != nil {
		return result, err
	}
	cols, err := columnsFor[R](exportMode)
	if err != nil {
		return result, err
	}
	o := configure(opts)
	var sheet sheetWriter
	defer sheet.close()
	if err := sheet.open(o.sheet); err != nil {
		return result, err
	}
	if err := sheet.writeHeader(cols.headers()); err != nil {
		return result, err
	}

	var record R
	value := reflect.ValueOf(&record).Elem()
	cells := make([]any, len(cols))
	for batch, err := range batches {
		if err != nil {
			return result, err
		}
		for _, item := range batch {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			record = row(item)
			if err := sheet.writeRow(cols, value, cells); err != nil {
				return result, err
			}
			result.Total++
			result.Succeeded++
		}
		if len(batch) > 0 {
			result.report(o.progress)
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	return result, sheet.save(dst)
}

type sheetWriter struct {
	book    *excelize.File
	stream  *excelize.StreamWriter
	headers []any
	row     int
}

func (s *sheetWriter) open(name string) error {
	s.book = excelize.NewFile()
	first := s.book.GetSheetName(0)
	if name == "" {
		name = first
	} else if err := s.book.SetSheetName(first, name); err != nil {
		return err
	}
	var err error
	s.stream, err = s.book.NewStreamWriter(name)
	return err
}

const textFormat = 49 // Excel's built-in @ format

// Templates and correction files are both edited before import.
func (s *sheetWriter) openInput(name string, cols columns, extra ...any) error {
	if err := s.open(name); err != nil {
		return err
	}
	style, err := s.book.NewStyle(&excelize.Style{NumFmt: textFormat})
	if err != nil {
		return err
	}
	for i, col := range cols {
		if !col.isString {
			continue
		}
		if err := s.stream.SetColStyle(i+1, i+1, style); err != nil {
			return err
		}
	}
	return s.writeHeader(append(cols.headers(), extra...))
}

func (s *sheetWriter) writeHeader(headers []any) error {
	s.headers = headers
	return s.append(headers)
}

func (s *sheetWriter) append(cells []any) error {
	for i, cell := range cells {
		if text, ok := cell.(string); ok && exceedsCellLimit(text) {
			return fmt.Errorf("excel: row %d, column %q exceeds %d UTF-16 units", s.row+1, s.headers[i], excelize.TotalCellChars)
		}
	}
	s.row++
	return s.stream.SetRow("A"+strconv.Itoa(s.row), cells)
}

// Excelize silently truncates long strings when writing the worksheet.
func exceedsCellLimit(text string) bool {
	if len(text) <= excelize.TotalCellChars {
		return false
	}
	units := 0
	for _, r := range text {
		units += utf16.RuneLen(r)
		if units > excelize.TotalCellChars {
			return true
		}
	}
	return false
}

func (s *sheetWriter) writeRow(cols columns, row reflect.Value, cells []any) error {
	for i, col := range cols {
		value, err := col.encode(row)
		if err != nil {
			return fmt.Errorf("excel: row %d, column %q: %w", s.row+1, col.title, err)
		}
		cells[i] = value
	}
	return s.append(cells)
}

func (s *sheetWriter) save(dst io.Writer) error {
	if err := s.stream.Flush(); err != nil {
		return err
	}
	return s.book.Write(dst)
}

func (s *sheetWriter) close() {
	if s.book != nil {
		s.book.Close()
	}
}
