package excel

import (
	"fmt"
	"reflect"
	"strings"
)

type columnMode int

const (
	importMode columnMode = iota
	exportMode
)

type column struct {
	title    string
	field    int
	source   int
	text     bool
	isString bool
}

type columns []column

func columnsFor[R any](mode columnMode) (columns, error) {
	t := reflect.TypeFor[R]()
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("excel: expected a struct, got %s", t)
	}

	codec := textUnmarshaler
	if mode == exportMode {
		codec = textMarshaler
	}
	var cols columns
	seen := make(map[string]bool)
	for i := range t.NumField() {
		field := t.Field(i)
		title := strings.TrimSpace(field.Tag.Get("excel"))
		if !field.IsExported() || title == "" || title == "-" {
			continue
		}
		if seen[title] {
			return nil, fmt.Errorf("excel: duplicate header %q in %s", title, t)
		}
		seen[title] = true
		typ := field.Type
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		col := column{
			title: title, field: i,
			text:     reflect.PointerTo(typ).Implements(codec),
			isString: typ.Kind() == reflect.String,
		}
		if !col.text && !scalar(typ.Kind()) {
			return nil, fmt.Errorf("excel: unsupported field %s.%s (%s)", t, field.Name, field.Type)
		}
		cols = append(cols, col)
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("excel: no columns declared on %s", t)
	}
	return cols, nil
}

func (cols columns) failureTitles() (string, string) {
	taken := make(map[string]bool, len(cols))
	for _, col := range cols {
		taken[col.title] = true
	}
	available := func(base string) string {
		name := base
		for n := 2; taken[name]; n++ {
			name = fmt.Sprintf("%s（%d）", base, n)
		}
		return name
	}
	return available("原行号"), available("失败原因")
}

func (cols columns) headers() []any {
	headers := make([]any, len(cols))
	for i, col := range cols {
		headers[i] = col.title
	}
	return headers
}

func (s *sheetReader) matchHeaders(headers []string) error {
	positions := make(map[string]int, len(headers))
	for i, name := range headers {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, ok := positions[name]; ok {
			return &HeaderError{Kind: DuplicateHeader, Column: name}
		}
		positions[name] = i
	}
	for i, col := range s.cols {
		pos, ok := positions[col.title]
		if !ok {
			return &HeaderError{Kind: MissingHeader, Column: col.title}
		}
		s.cols[i].source = pos
	}
	return nil
}
