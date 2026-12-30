package plugininstall

import (
	"fmt"
	"go/ast"
	"go/token"
	"maps"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"

	"go.catchadmin.com/catchadmin/internal/dependencies"
	"go.catchadmin.com/catchadmin/internal/devtools/project"
	"go.catchadmin.com/catchadmin/internal/devtools/report"
	"go.catchadmin.com/catchadmin/plugin"
)

func pluginLiteral(expr ast.Expr, name string, imports map[string]string) *ast.CompositeLit {
	lit, ok := expr.(*ast.CompositeLit)
	if !ok {
		return nil
	}
	sel, ok := lit.Type.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name || project.SelectorPackage(sel.X, imports) != project.CoreModule+"/plugin" {
		return nil
	}
	return lit
}

// Only resolve inline literals and simple top-level := declarations in Entry.
func (info *installInfo) entryManifest(fset *token.FileSet, file *ast.File) (*ast.CompositeLit, error) {
	var body *ast.BlockStmt
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "Entry" {
			body = fn.Body
			break
		}
	}
	if body == nil || len(body.List) == 0 {
		return nil, nil
	}
	imports := project.Imports(file)
	var result ast.Expr
	if ret, ok := body.List[len(body.List)-1].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
		result = ast.Unparen(ret.Results[0])
	}
	resolve := func(expr ast.Expr, kind string) *ast.CompositeLit {
		if id, ok := ast.Unparen(expr).(*ast.Ident); ok && id.Obj != nil {
			if def, ok := id.Obj.Decl.(*ast.AssignStmt); ok && def.Tok == token.DEFINE && len(def.Rhs) == 1 {
				expr = def.Rhs[0]
			}
		}
		return pluginLiteral(ast.Unparen(expr), kind, imports)
	}
	entry := resolve(result, "Entry")
	source := ast.Unparen(field(entry, "Manifest"))
	manifest := resolve(source, "Manifest")
	decl := field(manifest, "Dependencies")
	deps := pluginLiteral(ast.Unparen(decl), "Dependencies", imports)
	backend := field(deps, "Backend")
	invalid := func(n ast.Node) error {
		pos := fset.Position(n.Pos())
		return fmt.Errorf("plugin.go:%d:%d: expected a static literal for Manifest.Dependencies.Backend", pos.Line, pos.Column)
	}
	if decl != nil && deps == nil {
		return nil, invalid(decl)
	}
	// Never choose a module pin from one of several possible returns.
	var unsupported ast.Node
	returns := 0
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			returns++
		case *ast.AssignStmt:
			if id, ok := x.Lhs[0].(*ast.Ident); ok && len(x.Lhs) == 1 && id.Name == "_" {
				return false
			}
			for _, lhs := range x.Lhs {
				if x.Tok != token.DEFINE && writesBackend(lhs, result, source, backend != nil) {
					unsupported = lhs
				}
			}
		case *ast.CompositeLit:
			if x != deps && pluginLiteral(x, "Dependencies", imports) != nil && field(x, "Backend") != nil {
				unsupported = x
			}
		}
		return true
	})
	if unsupported != nil {
		return nil, invalid(unsupported)
	}
	if returns != 1 {
		if backend != nil {
			return nil, invalid(backend)
		}
		return nil, nil
	}
	return manifest, info.readBackend(deps, invalid)
}

func (info *installInfo) readBackend(deps *ast.CompositeLit, invalid func(ast.Node) error) error {
	if deps == nil {
		return nil
	}
	for _, item := range deps.Elts {
		if _, ok := item.(*ast.KeyValueExpr); !ok {
			return invalid(item)
		}
	}
	backend := field(deps, "Backend")
	if backend == nil {
		return nil
	}
	lit, ok := ast.Unparen(backend).(*ast.CompositeLit)
	if !ok {
		return invalid(backend)
	}
	pins := make(map[string]string, len(lit.Elts))
	for _, item := range lit.Elts {
		kv, ok := item.(*ast.KeyValueExpr)
		if !ok {
			return invalid(item)
		}
		key, value := project.LiteralString(kv.Key), project.LiteralString(kv.Value)
		if key == "" || value == "" || pins[key] != "" {
			return invalid(item)
		}
		pins[key] = value
	}
	info.Dependencies.Backend = pins
	return dependencies.ValidateBackend(info.ID, pins)
}

// Check writes to the returned Entry or its Manifest, never plugin map edits.
func writesBackend(lhs, result, source ast.Expr, pinned bool) bool {
	if ix, ok := lhs.(*ast.IndexExpr); ok {
		lhs = ix.X
	}
	// Match [Manifest.]Dependencies[.Backend] without interpreting Go expressions.
	strip := func(name string) bool {
		sel, ok := ast.Unparen(lhs).(*ast.SelectorExpr)
		if ok && sel.Sel.Name == name {
			lhs = sel.X
			return true
		}
		return false
	}
	strip("Backend")
	if !strip("Dependencies") && !pinned {
		return false
	}
	strip("Manifest")
	id, ok := ast.Unparen(lhs).(*ast.Ident)
	e, _ := result.(*ast.Ident)
	m, _ := source.(*ast.Ident)
	return ok && (result == nil || e != nil && id.Obj == e.Obj || m != nil && id.Obj == m.Obj)
}

func field(lit *ast.CompositeLit, name string) ast.Expr {
	if lit == nil {
		return nil
	}
	return project.LiteralField(lit, name)
}

// The preview never executes Go code. Installs and locked retries use the catalog.
func (info *installInfo) previewPlugins(manifest *ast.CompositeLit) error {
	ids := map[string]bool{}
	read := func(expr ast.Expr) map[string]string {
		lit, ok := ast.Unparen(expr).(*ast.CompositeLit)
		if !ok {
			return nil
		}
		out := map[string]string{}
		for _, item := range lit.Elts {
			kv, ok := item.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			id := project.LiteralString(kv.Key)
			if !project.ValidPluginID(id) {
				continue
			}
			ids[id] = true
			if v, ok := kv.Value.(*ast.BasicLit); ok {
				out[id] = strings.TrimSpace(project.LiteralString(v))
			}
		}
		return out
	}
	deps, _ := ast.Unparen(field(manifest, "Dependencies")).(*ast.CompositeLit)
	var err error
	info.Dependencies.Plugins, err = dependencies.Merge(info.ID, read(field(manifest, "Requires")), read(field(deps, "Plugins")))
	info.Requires = slices.Sorted(maps.Keys(ids))
	return err
}

func (info *installInfo) checkDependencies(catalog *plugin.Catalog, r *report.Report) {
	path := "plugins/" + info.ID + "/plugin.go"
	for _, id := range info.Requires {
		entry, ok := catalog.Lookup(id)
		if want, known := info.Dependencies.Plugins[id]; known {
			constraint, err := semver.NewConstraint(want)
			if id == info.ID || err != nil || strings.TrimSpace(want) == "" {
				r.Fail("dependency_conflict", path, fmt.Sprintf("Plugin %s has invalid dependency %s %q", info.ID, id, want))
				continue
			}
			if ok && !constraint.Check(semver.MustParse(entry.Manifest.Version)) {
				r.Fail("dependency_conflict", path, fmt.Sprintf("Plugin %s requires %s %s, found %s", info.ID, id, want, entry.Manifest.Version))
			}
		}
		if !ok {
			r.Warn("missing_dependency", path, "Plugin not registered: "+id)
		}
	}
}
