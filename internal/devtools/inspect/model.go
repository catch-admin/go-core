package inspect

import (
	"cmp"
	"context"
	"go/ast"
	"go/types"
	"path"
	"reflect"
	"strings"

	"go.laravel.com/db"
	dbschema "go.laravel.com/schema"
	"go.laravel.com/str"

	"go.catchadmin.com/catchadmin/internal/devtools/project"
	"go.catchadmin.com/catchadmin/plugin"
)

type Model struct {
	sourceRef
	Plugin      string       `json:"plugin,omitempty"`
	Table       string       `json:"table,omitempty"`
	TableSource string       `json:"table_source"`
	Fields      []modelField `json:"fields"`
}

type modelField struct {
	Line     int    `json:"-"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Column   string `json:"column,omitempty"`
	JSON     string `json:"json,omitempty"`
	Relation string `json:"relation,omitempty"`
}

func (s *Source) inspectModels(ctx context.Context, q *Query, entries []plugin.Entry) {
	var models []Model
	table := tableInfo{Name: q.Table}
	for _, dir := range sourceRoots(entries, q.Plugin == "") {
		for _, m := range s.Models(dir) {
			if q.Model != "" && m.Name == q.Model || q.Table != "" && m.Table == q.Table {
				models = append(models, m)
			}
		}
		if q.Table != "" {
			table.Migrations = append(table.Migrations, s.migrations(dir, q.Table)...)
		}
	}
	if q.Model != "" {
		if len(models) == 0 {
			s.Report.Fail("unknown_model", "", "No matching model in host sources: "+q.Model)
		}
		s.Report.Data = struct {
			Models []Model `json:"models"`
		}{models}
		return
	}
	table.Models = models
	hasSource := len(models)+len(table.Migrations) > 0
	if !hasSource && q.Plugin != "" {
		s.Report.Fail("unknown_table", "", "No model or migration for this table in plugin "+q.Plugin)
		return
	}
	table.Status = table.readSchema(ctx)
	switch table.Status {
	case "missing":
		if hasSource {
			s.Report.Warn("table_missing", "", "Table is declared in source but missing from the default database.")
		} else {
			s.Report.Fail("unknown_table", "", "No matching table: "+q.Table)
		}
	case "unavailable":
		if hasSource {
			s.Report.Warn("schema_unavailable", "", "Cannot read database metadata. Showing source declarations only.")
		} else {
			s.Report.Fail("schema_unavailable", "", "Cannot read database metadata and no matching declaration was found.")
		}
	}
	s.Report.Data = struct {
		Table tableInfo `json:"table"`
	}{table}
}

// TableName can be declared in a different file. Never run host code to resolve it.
func (s *Source) Models(dir string) []Model {
	var models []Model
	overrides := map[string]string{}
	s.goFiles(path.Join(dir, "models"), isGoSource, func(f goSource) {
		imports := project.Imports(f.File)
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv != nil && d.Name.Name == "TableName" {
					name := strings.TrimSuffix(handlerName(d), ".TableName")
					overrides[path.Join(path.Dir(f.path), name)] = returnedString(d)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if t, ok := spec.(*ast.TypeSpec); ok && t.Name.IsExported() {
						if st, ok := t.Type.(*ast.StructType); ok {
							models = append(models, f.readModel(t, st, imports))
						}
					}
				}
			}
		}
	})
	var result []Model
	for _, m := range models {
		if name, ok := overrides[path.Join(path.Dir(m.Path), m.Name)]; ok {
			m.Table, m.TableSource = name, "TableName"
			if name == "" {
				m.TableSource = "dynamic"
			}
		}
		if m.TableSource == "" {
			continue
		}
		if dir != "." {
			m.Plugin = path.Base(dir)
		}
		result = append(result, m)
	}
	return result
}

func returnedString(fn *ast.FuncDecl) string {
	if fn.Body != nil && len(fn.Body.List) == 1 {
		if ret, ok := fn.Body.List[0].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
			return project.LiteralString(ret.Results[0])
		}
	}
	return ""
}

func (f goSource) readModel(t *ast.TypeSpec, st *ast.StructType, imports map[string]string) Model {
	m := Model{sourceRef: f.ref(t.Name.Name, t)}
	for _, field := range st.Fields.List {
		if len(field.Names) == 0 {
			sel, ok := field.Type.(*ast.SelectorExpr)
			if ok && sel.Sel.Name == "Model" && project.SelectorPackage(sel.X, imports) == "go.laravel.com/model" {
				m.TableSource = "convention"
				m.Table = str.Plural(str.Snake(m.Name))
			}
			continue
		}
		m.Fields = append(m.Fields, modelFields(field, f.fset.PositionFor(field.Pos(), false).Line)...)
	}
	return m
}

func modelFields(field *ast.Field, line int) []modelField {
	tag := reflect.StructTag(project.LiteralString(field.Tag))
	column, _, _ := strings.Cut(tag.Get("db"), ",")
	jsonName, _, _ := strings.Cut(tag.Get("json"), ",")
	relation := tag.Get("model")
	var fields []modelField
	for _, id := range field.Names {
		if !id.IsExported() || column == "-" && relation == "" {
			continue
		}
		f := modelField{Line: line, Name: id.Name, Type: types.ExprString(field.Type), JSON: jsonName, Relation: relation}
		if relation == "" {
			f.Column = cmp.Or(column, str.Snake(id.Name))
		}
		fields = append(fields, f)
	}
	return fields
}

func (s *Source) migrations(dir, table string) []sourceRef {
	var refs []sourceRef
	s.goFiles(path.Join(dir, "database/migrations"), isGoSource, func(f goSource) {
		imports := project.Imports(f.File)
		for node := range ast.Preorder(f.File) {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 || project.LiteralString(call.Args[1]) != table {
				continue
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if ok && project.SelectorPackage(sel.X, imports) == "go.laravel.com/schema" && (sel.Sel.Name == "Create" || sel.Sel.Name == "Alter") {
				refs = append(refs, f.ref(sel.Sel.Name, call))
			}
		}
	})
	return refs
}

type tableInfo struct {
	Name        string           `json:"name"`
	Status      string           `json:"status"`
	Models      []Model          `json:"models"`
	Migrations  []sourceRef      `json:"migrations"`
	Columns     []columnInfo     `json:"columns"`
	Indexes     []indexInfo      `json:"indexes"`
	ForeignKeys []foreignKeyInfo `json:"foreign_keys"`
}

type columnInfo struct {
	Name          string `json:"name"`
	Type          string `json:"type"`
	Nullable      bool   `json:"nullable"`
	AutoIncrement bool   `json:"auto_increment"`
}

type indexInfo struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
	Unique  bool     `json:"unique"`
	Primary bool     `json:"primary"`
}

type foreignKeyInfo struct {
	Name           string   `json:"name"`
	Columns        []string `json:"columns"`
	ForeignTable   string   `json:"foreign_table"`
	ForeignColumns []string `json:"foreign_columns"`
}

// Only expose structural metadata. SQL defaults, comments and driver errors can contain private values.
func (t *tableInfo) readSchema(ctx context.Context) string {
	if db.From(ctx) == nil {
		return "unavailable"
	}
	exists, err := dbschema.HasTable(ctx, t.Name)
	if err != nil {
		return "unavailable"
	}
	if !exists {
		return "missing"
	}
	columns, err := dbschema.Columns(ctx, t.Name)
	if err != nil {
		return "unavailable"
	}
	indexes, err := dbschema.Indexes(ctx, t.Name)
	if err != nil {
		return "unavailable"
	}
	keys, err := dbschema.ForeignKeys(ctx, t.Name)
	if err != nil {
		return "unavailable"
	}
	for _, c := range columns {
		t.Columns = append(t.Columns, columnInfo{c.Name, c.Type, c.Nullable, c.AutoIncrement})
	}
	for _, i := range indexes {
		t.Indexes = append(t.Indexes, indexInfo{i.Name, i.Columns, i.Unique, i.Primary})
	}
	for _, k := range keys {
		t.ForeignKeys = append(t.ForeignKeys, foreignKeyInfo{k.Name, k.Columns, k.ForeignTable, k.ForeignColumns})
	}
	return "present"
}
