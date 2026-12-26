package excel

import (
	"context"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"

	"github.com/xuri/excelize/v2"
)

// Import matches headers by title and calls save once for each nonblank row.
// Conversion errors and [Reject] skip a row. Other errors stop the import.
func Import[R any](ctx context.Context, src io.Reader, save func(context.Context, R) error,
	opts ...Option,
) (Result, error) {
	var result Result
	if err := ctx.Err(); err != nil {
		return result, err
	}
	cols, err := columnsFor[R](importMode)
	if err != nil {
		return result, err
	}
	o := configure(opts)
	input := sheetReader{cols: cols}
	defer input.close()
	if err := input.open(src, o.sheet); err != nil {
		return result, err
	}
	o.sheet = input.name

	var failures sheetWriter
	defer failures.close()
	line := 1
	for input.rows.Next() {
		line++
		if err := ctx.Err(); err != nil {
			return result, err
		}
		cells, err := input.read()
		if err != nil {
			return result, fmt.Errorf("excel: row %d: %w", line, err)
		}
		if cols.blank(cells) {
			continue
		}

		record, err := decodeRow[R](cols, cells)
		if err == nil {
			err = save(ctx, record)
		}
		if err != nil {
			reason, ok := rowRejection(err)
			if !ok {
				return result, fmt.Errorf("excel: row %d: %w", line, err)
			}
			if err := failures.reject(o, cols, cells, line, reason); err != nil {
				return result, err
			}
			result.Failed++
		} else {
			result.Succeeded++
		}
		result.Total++
		if result.Total%batchSize == 0 {
			result.report(o.progress)
		}
	}
	if err := input.rows.Error(); err != nil {
		return result, err
	}
	if result.Total%batchSize != 0 {
		result.report(o.progress)
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if failures.book != nil {
		return result, failures.save(o.failures)
	}
	return result, nil
}

type sheetReader struct {
	book    *excelize.File
	name    string
	cols    columns
	rows    *excelize.Rows
	display *excelize.Rows
}

func (s *sheetReader) open(src io.Reader, name string) error {
	var err error
	s.book, err = excelize.OpenReader(src)
	if err != nil {
		return err
	}
	if name == "" {
		name = s.book.GetSheetName(0)
	}
	s.name = name
	s.rows, err = s.book.Rows(name)
	if err != nil {
		return err
	}
	if err := s.readHeader(); err != nil {
		return err
	}

	if !hasNumberFormat(s.book) || !slices.ContainsFunc(s.cols, func(c column) bool { return c.isString }) {
		return nil
	}
	s.display, err = s.book.Rows(name)
	if err != nil {
		return err
	}
	_, err = nextDisplayRow(s.display)
	return err
}

// Only number formats such as "00000" need a second pass for displayed codes.
func hasNumberFormat(book *excelize.File) bool {
	styles := book.Styles
	if styles == nil || styles.CellXfs == nil {
		return false
	}
	for _, xf := range styles.CellXfs.Xf {
		if id := xf.NumFmtID; id != nil && *id != 0 && *id != textFormat {
			return true
		}
	}
	return false
}

func (s *sheetReader) close() {
	if s.display != nil {
		s.display.Close()
	}
	if s.rows != nil {
		s.rows.Close()
	}
	if s.book != nil {
		s.book.Close()
	}
}

func (s *sheetReader) read() ([]string, error) {
	cells, err := s.rows.Columns(excelize.Options{RawCellValue: true})
	if err != nil {
		return nil, err
	}
	if s.display != nil {
		displayed, err := nextDisplayRow(s.display)
		if err != nil {
			return nil, err
		}
		for _, col := range s.cols {
			if col.isString && col.value(cells) != "" && col.value(displayed) != "" {
				cells[col.source] = displayed[col.source]
			}
		}
	}
	return cells, nil
}

func nextDisplayRow(rows *excelize.Rows) ([]string, error) {
	if rows.Next() {
		return rows.Columns()
	}
	if err := rows.Error(); err != nil {
		return nil, err
	}
	return nil, io.ErrUnexpectedEOF
}

func (s *sheetReader) readHeader() error {
	if !s.rows.Next() {
		if err := s.rows.Error(); err != nil {
			return err
		}
		return &HeaderError{Kind: MissingHeaderRow}
	}
	headers, err := s.rows.Columns()
	if err != nil {
		return err
	}
	return s.matchHeaders(headers)
}

func (c column) value(cells []string) string {
	if c.source >= len(cells) {
		return ""
	}
	return cells[c.source]
}

func (cols columns) blank(cells []string) bool {
	for _, col := range cols {
		if strings.TrimSpace(col.value(cells)) != "" {
			return false
		}
	}
	return true
}

func decodeRow[R any](cols columns, cells []string) (R, error) {
	var record R
	v := reflect.ValueOf(&record).Elem()
	var messages []string
	for _, col := range cols {
		if message := col.decode(v, col.value(cells)); message != "" {
			messages = append(messages, message)
		}
	}
	if len(messages) > 0 {
		return record, Reject(strings.Join(messages, "；"))
	}
	return record, nil
}

func (s *sheetWriter) reject(o options, cols columns, cells []string, line int, reason rejection) error {
	if o.failures == nil {
		return nil
	}
	if s.book == nil {
		lineTitle, reasonTitle := cols.failureTitles()
		if err := s.openInput(o.sheet, cols, lineTitle, reasonTitle); err != nil {
			return err
		}
	}
	record := make([]any, 0, len(cols)+2)
	for _, col := range cols {
		record = append(record, col.value(cells))
	}
	record = append(record, line, string(reason))
	return s.append(record)
}
