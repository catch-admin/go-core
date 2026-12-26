package generator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/date"

	"go.catchadmin.com/catchadmin/internal/devtools/project"
	"go.catchadmin.com/catchadmin/internal/devtools/report"
	"go.catchadmin.com/catchadmin/plugin"
)

func CRUD(ctx context.Context, catalog *plugin.Catalog, id, name, spec string, r *report.Report) {
	if !project.ValidPluginID(id) || id == "admin" {
		r.Fail("invalid_id", "", "Invalid plugin ID: "+id)
		return
	}
	root := config.From(ctx).App.BasePath
	specPath := spec
	if specPath != "" && !filepath.IsAbs(specPath) {
		specPath = filepath.Join(root, specPath)
	}
	s, err := readCRUD(id, name, specPath)
	if err != nil {
		r.Fail("invalid_spec", spec, err.Error())
		return
	}
	dir := "plugins/" + id + "/"
	data, err := os.ReadFile(filepath.Join(root, dir, "plugin.go"))
	if err != nil {
		r.Fail("missing_plugin", dir+"plugin.go", "Create the plugin with catch:make:plugin first")
		return
	}
	next, err := s.register(data)
	if err != nil {
		r.Fail("registration_conflict", dir+"plugin.go", err.Error())
		return
	}
	registered := bytes.Equal(data, next)
	if !registered && catalog.HasRoute(s.Permission()+".index") {
		r.Fail("registration_conflict", dir+"plugin.go", "Route already registered: "+s.Permission()+".index")
		return
	}
	r.Update(dir+"plugin.go", data, next)
	s.addOperations(root, dir+"operations.go", r, registered)
	if r.Failed() {
		return
	}

	const migrations = "database/migrations/"
	prefix := date.Now(ctx).Format("2006_01_02_150405")
	suffix := "_create_" + s.Table
	s.Migration = prefix + suffix
	// Keep the original migration name even when generation is retried later.
	entries, err := os.ReadDir(filepath.Join(root, dir, migrations))
	if err != nil && !os.IsNotExist(err) {
		r.Fail("read_failed", dir+migrations, err.Error())
		return
	}
	for _, file := range entries {
		if strings.HasSuffix(file.Name(), suffix+".go") {
			s.Migration = strings.TrimSuffix(file.Name(), ".go")
			break
		}
	}
	s.addRegistration(root, dir+"routes/admin.go", r, "Admin", "mount"+s.Name,
		"package routes\n\nimport \"go.laravel.com/routing\"\n\nfunc Admin(router *routing.Router) {\n}\n",
		"mount"+s.Name+"(router)")
	s.addRegistration(root, dir+migrations+"migrations.go", r, "All", "create"+s.Name+"Table",
		"package migrations\n\nimport \"go.laravel.com/db\"\n\nvar All = []db.Migration{\n}\n",
		fmt.Sprintf("{Name: %q, Run: create%sTable},", s.Migration, s.Name))
	if r.Failed() {
		return
	}
	r.Data = map[string]string{
		"next": "Register " + id + ".Entry() in the host if needed, then recompile and run go run . catch:gen:types --plugin=" + id + " --json before building the frontend.",
	}
	render(r, "crud", dir, s, []target{
		{"resources", "resources.go"},
		{"resource", "resource_" + s.File + ".go"},
		{"migration", migrations + s.Migration + ".go"},
		{"model", "models/" + s.File + ".go"},
		{"request", "handlers/requests/" + s.File + ".go"},
		{"handler", "handlers/" + s.File + ".go"},
		{"route", "routes/resource_" + s.File + ".go"},
		{"test", "tests/resource_" + s.File + "_test.go"},
		{"api", "web/api/" + s.Page + ".ts"},
		{"index", "web/pages/" + s.Page + "/index.vue"},
		{"form", "web/pages/" + s.Page + "/form.vue"},
	})
}

// Register resources only in the ordinary Entry scaffold. Custom entry points
// can have application-specific dependencies and route composition.
func (s crudSpec) register(data []byte) ([]byte, error) {
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, "plugin.go", data, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	unsupported := errors.New("expected the plugin.go scaffold with Operations: operations(), Locales: locales and Entry returning entry")
	if file.Name.Name != s.Plugin {
		return nil, unsupported
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "Entry" || fn.Body == nil {
			continue
		}
		body := fn.Body.List
		if len(body) < 2 {
			return nil, unsupported
		}
		assign, ok := body[0].(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 || fmt.Sprint(assign.Lhs[0]) != "entry" {
			return nil, unsupported
		}
		literal, ok := assign.Rhs[0].(*ast.CompositeLit)
		if !ok || len(literal.Elts) != 2 || !scaffoldDefinition(project.LiteralField(literal, "Plugin")) {
			return nil, unsupported
		}
		last, ok := body[len(body)-1].(*ast.ReturnStmt)
		if !ok || len(last.Results) != 1 || fmt.Sprint(last.Results[0]) != "entry" {
			return nil, unsupported
		}
		name := "register" + s.Name
		var code string
		if len(body) == 2 {
			code = "registerResources(&entry)\n"
		}
		for _, stmt := range body[1 : len(body)-1] {
			expr, ok := stmt.(*ast.ExprStmt)
			if !ok {
				return nil, unsupported
			}
			call, ok := expr.X.(*ast.CallExpr)
			if !ok || !strings.HasPrefix(fmt.Sprint(call.Fun), "register") {
				return nil, unsupported
			}
			if fmt.Sprint(call.Fun) == name {
				return data, nil
			}
		}
		return insertAt(data, fs.Position(last.Pos()).Offset, code+name+"(&entry)\n"), nil
	}
	return nil, unsupported
}

func scaffoldDefinition(expr ast.Expr) bool {
	def, ok := expr.(*ast.CompositeLit)
	return ok && len(def.Elts) == 2 && nodeText(def.Type) == "plugin.Definition" &&
		nodeText(project.LiteralField(def, "Operations")) == "operations()" &&
		nodeText(project.LiteralField(def, "Locales")) == "locales"
}

func nodeText(node ast.Node) string {
	if node == nil {
		return ""
	}
	var b strings.Builder
	if err := format.Node(&b, token.NewFileSet(), node); err != nil {
		return ""
	}
	return b.String()
}

func returnedSlice(file *ast.File, name, sliceType string) *ast.CompositeLit {
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != name || fn.Type.Params.NumFields() != 0 || fn.Body == nil || len(fn.Body.List) != 1 {
			continue
		}
		if ret, ok := fn.Body.List[0].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
			if list, ok := ret.Results[0].(*ast.CompositeLit); ok && nodeText(list.Type) == sliceType {
				return list
			}
		}
	}
	return nil
}

// Append to the returned slice without rewriting hand-written declarations or comments.
func (s crudSpec) addOperations(root, path string, r *report.Report, registered bool) {
	data, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		r.Fail("read_failed", path, err.Error())
		return
	}
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, path, data, parser.SkipObjectResolution)
	if err != nil {
		r.Fail("registration_conflict", path, err.Error())
		return
	}
	list := returnedSlice(file, "operations", "[]plugin.Operation")
	imports := project.Imports(file)
	if file.Name.Name != s.Plugin || imports["plugin"] != project.CoreModule+"/plugin" || list == nil {
		r.Fail("registration_conflict", path, "Expected operations() returning a []plugin.Operation literal")
		return
	}
	var missing []string
	for _, suffix := range []string{"handlers/requests", "models"} {
		pkg := "plugins/" + s.Plugin + "/" + suffix
		name := filepath.Base(pkg)
		if imports[name] == pkg {
			continue
		}
		if registered || imports[name] != "" || slices.ContainsFunc(file.Imports, func(i *ast.ImportSpec) bool { return project.LiteralString(i.Path) == pkg }) {
			r.Fail("registration_conflict", path, "Expected "+pkg+" imported as "+name)
			return
		}
		missing = append(missing, pkg)
	}

	prefix := s.Permission() + "."
	model := "models." + s.Name + "{}"
	rows := map[string]string{}
	var content strings.Builder
	add := func(action, fields string) {
		route := prefix + action
		rows[route] = "{Route: " + strconv.Quote(route) + fields + "}"
		content.WriteString(rows[route] + ",\n")
	}
	add("index", ", Query: requests."+s.Name+"Filters{}, Response: "+model+", Page: true")
	add("show", ", Response: "+model)
	add("store", ", Body: requests."+s.StoreForm()+"{}, Response: "+model)
	add("update", ", Body: requests."+s.UpdateForm()+"{}, Response: "+model)
	add("destroy", "")
	for _, item := range list.Elts {
		op, ok := item.(*ast.CompositeLit)
		if !ok {
			r.Fail("registration_conflict", path, "Expected literal operation declarations")
			return
		}
		route := project.LiteralString(project.LiteralField(op, "Route"))
		if route == "" {
			r.Fail("registration_conflict", path, "Expected a literal Route name")
			return
		}
		if want, exists := rows[route]; exists {
			if !registered || want == "" || nodeText(item) != want {
				r.Conflict(path, "Review existing operation "+route)
				return
			}
			rows[route] = ""
		}
	}
	if registered {
		for _, row := range rows {
			if row != "" {
				r.Conflict(path, "Expected all five CRUD operations for "+s.Permission())
				return
			}
		}
		r.Update(path, data, data)
		return
	}
	out := insertAt(data, fs.Position(list.Rbrace).Offset, "\n"+content.String())
	if n := len(list.Elts); n > 0 {
		// A single-line literal can omit its trailing comma.
		last := fs.Position(list.Elts[n-1].End()).Offset
		if len(bytes.TrimSpace(data[last:fs.Position(list.Rbrace).Offset])) == 0 {
			out = insertAt(out, last, ",")
		}
	}
	if len(missing) > 0 {
		out = insertImports(out, file, fs, missing...)
	}
	r.Update(path, data, out)
}

func (s crudSpec) addRegistration(root, path string, r *report.Report, container, symbol, initial, line string) {
	before, err := os.ReadFile(filepath.Join(root, path))
	if err != nil && !os.IsNotExist(err) {
		r.Fail("read_failed", path, err.Error())
		return
	}
	data := before
	if os.IsNotExist(err) {
		data = []byte(initial)
	}
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, path, data, parser.SkipObjectResolution)
	if err != nil {
		r.Fail("registration_conflict", path, err.Error())
		return
	}
	var end token.Pos
	found := false
	for node := range ast.Preorder(file) {
		switch d := node.(type) {
		case *ast.Ident:
			found = found || d.Name == symbol
		case *ast.FuncDecl:
			if d.Name.Name == container && d.Body != nil && len(d.Type.Params.List) == 1 && len(d.Type.Params.List[0].Names) == 1 && d.Type.Params.List[0].Names[0].Name == "router" {
				end = d.Body.Rbrace
			}
		case *ast.ValueSpec:
			if len(d.Names) == 1 && d.Names[0].Name == container && len(d.Values) == 1 {
				if list, ok := d.Values[0].(*ast.CompositeLit); ok {
					end = list.Rbrace
				}
			}
		}
	}
	if end == token.NoPos {
		r.Fail("registration_conflict", path, "Cannot find "+container)
		return
	}
	if !found {
		if container == "All" && bytes.Contains(data, []byte(`"`+s.Migration+`"`)) {
			r.Fail("registration_conflict", path, "Table already registered: "+s.Table)
			return
		}
		data = insertAt(data, fs.Position(end).Offset, line+"\n")
	}
	if before == nil {
		r.Add(path, data)
	} else {
		r.Update(path, before, data)
	}
}
