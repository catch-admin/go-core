package generator

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"strconv"

	"go.catchadmin.com/catchadmin/internal/devtools/project"
)

const PluginListPath = "plugins/plugins.go"

func RegisterPlugin(src []byte, id string) ([]byte, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, PluginListPath, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}

	target := "plugins/" + id
	aliases := make(map[string]string)
	for _, imp := range file.Imports {
		name, _ := strconv.Unquote(imp.Path.Value)
		alias := path.Base(name)
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		aliases[name] = alias
	}
	pkg := aliases[project.CoreModule+"/plugin"]
	list := returnedSlice(file, "All", "[]"+pkg+".Entry")
	if file.Name.Name != "plugins" || pkg == "" || list == nil {
		return nil, fmt.Errorf("expected plugins.All() returning a []plugin.Entry literal")
	}
	alias := aliases[target]
	newImport := alias == ""
	for _, arg := range list.Elts {
		entry, ok := arg.(*ast.CallExpr)
		if !ok || len(entry.Args) != 0 || !callsEntry(entry, "") {
			return nil, fmt.Errorf("custom plugin list: add %s.Entry() in the host", id)
		}
		if alias != "" && callsEntry(entry, alias) {
			return src, nil
		}
	}
	if alias == "" {
		alias = id
		for _, used := range aliases {
			if alias == used {
				return nil, fmt.Errorf("import name %q is already in use", alias)
			}
		}
	}
	if alias == "." || alias == "_" {
		return nil, fmt.Errorf("expected a named import of %s", target)
	}
	// Use token offsets to keep comments attached to the original calls.
	pos := fset.Position(list.Rbrace)
	text := alias + ".Entry()"
	switch {
	case pos.Line != fset.Position(list.Lbrace).Line:
		text += ",\n"
	case len(list.Elts) > 0:
		text = ", " + text
	}
	out := insertAt(src, pos.Offset, text)
	if newImport {
		out = insertImports(out, file, fset, target)
	}
	return out, nil
}

func insertImports(src []byte, file *ast.File, fset *token.FileSet, paths ...string) []byte {
	var text string
	for _, name := range paths {
		text += strconv.Quote(name) + "\n"
	}
	for _, decl := range file.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok || group.Tok != token.IMPORT {
			continue
		}
		if group.Lparen.IsValid() {
			pos := fset.Position(group.Rparen)
			if pos.Line == fset.Position(group.Lparen).Line {
				text = "\n" + text
			}
			return insertAt(src, pos.Offset, text)
		}
		pos := fset.Position(group.Specs[0].Pos()).Offset
		end := fset.Position(group.End()).Offset
		return insertAt(insertAt(src, end, "\n\n"+text+")"), pos, "(\n")
	}
	return src
}

func insertAt(data []byte, offset int, code string) []byte {
	return []byte(string(data[:offset]) + code + string(data[offset:]))
}

func callsEntry(call *ast.CallExpr, pkg string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Entry" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && (pkg == "" || id.Name == pkg)
}
