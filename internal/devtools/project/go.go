package project

import (
	"fmt"
	"go/ast"
	"go/token"
	"path"
	"regexp"
	"strconv"

	"go.catchadmin.com/catchadmin/plugin"
)

const CoreModule = "go.catchadmin.com/catchadmin"

var columnName = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

func ValidColumn(name string) bool { return columnName.MatchString(name) }

func ValidPluginID(id string) bool {
	switch id {
	case "main", "internal", "vendor", "testdata", "init":
		return false
	}
	return plugin.ValidID(id) && token.IsIdentifier(id)
}

func LiteralField(lit *ast.CompositeLit, name string) ast.Expr {
	for _, expr := range lit.Elts {
		if field, ok := expr.(*ast.KeyValueExpr); ok && fmt.Sprint(field.Key) == name {
			return field.Value
		}
	}
	return nil
}

func LiteralString(expr ast.Expr) string {
	if lit, ok := expr.(*ast.BasicLit); ok && lit != nil && lit.Kind == token.STRING {
		v, _ := strconv.Unquote(lit.Value)
		return v
	}
	return ""
}

func Imports(file *ast.File) map[string]string {
	imports := make(map[string]string)
	for _, item := range file.Imports {
		pkg := LiteralString(item.Path)
		alias := path.Base(pkg)
		if item.Name != nil {
			alias = item.Name.Name
		}
		imports[alias] = pkg
	}
	return imports
}

func SelectorPackage(expr ast.Expr, imports map[string]string) string {
	if id, ok := expr.(*ast.Ident); ok {
		return imports[id.Name]
	}
	return ""
}
