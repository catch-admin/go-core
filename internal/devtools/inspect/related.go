package inspect

import (
	"go/ast"
	"path"
	"slices"
	"strings"

	"go.catchadmin.com/catchadmin/internal/devtools/project"
)

type relatedInfo struct {
	Basis    string       `json:"basis"`
	Requests []sourceRef  `json:"requests"`
	Models   []Model      `json:"models"`
	Helpers  []helperInfo `json:"helpers"`
	API      []sourceRef  `json:"api"`
	Callers  []sourceRef  `json:"callers"`
	Tests    []sourceRef  `json:"tests"`
}

type helperInfo struct {
	sourceRef
	OtherCallers []sourceRef `json:"other_callers"`
}

func (s *Source) related(q *Query, route routeInfo) *relatedInfo {
	info := &relatedInfo{Basis: "static_candidates"}
	roots := sourceRoots(q.Catalog.Entries(), true)
	if route.Source.Path == "" {
		s.Report.Warn("handler_source_unavailable", "", "Cannot locate source for "+route.Handler)
	} else {
		s.relatedGo(info, route, roots)
	}
	s.relatedWeb(info, route, q.Prefix, roots)
	for _, dir := range roots {
		if dir == "." {
			dir = "tests"
		}
		s.goFiles(dir, isGoTest, func(f goSource) {
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || !strings.HasPrefix(fn.Name.Name, "Test") {
					continue
				}
				if testReferencesRoute(fn, route) {
					info.Tests = append(info.Tests, f.ref(fn.Name.Name, fn))
				}
			}
		})
	}
	return info
}

func testReferencesRoute(fn *ast.FuncDecl, route routeInfo) bool {
	paths := map[string]string{}
	for node := range ast.Preorder(fn) {
		switch n := node.(type) {
		case *ast.BasicLit:
			if value := project.LiteralString(n); value != "" && (value == route.Name || value == route.Permission) {
				return true
			}
		case *ast.ValueSpec:
			if len(n.Names) == 1 && len(n.Values) == 1 {
				paths[n.Names[0].Name] = project.LiteralString(n.Values[0])
			}
		case *ast.CallExpr:
			sel, ok := n.Fun.(*ast.SelectorExpr)
			if !ok || len(n.Args) == 0 {
				continue
			}
			method := strings.ToUpper(strings.TrimSuffix(sel.Sel.Name, "JSON"))
			if !slices.Contains(route.Methods, method) {
				continue
			}
			arg := n.Args[0]
			if sum, ok := arg.(*ast.BinaryExpr); ok && strings.HasPrefix(project.LiteralString(sum.Y), "?") {
				arg = sum.X
			}
			value := project.LiteralString(arg)
			if id, ok := arg.(*ast.Ident); ok {
				value = paths[id.Name]
			}
			if uri, _, _ := strings.Cut(value, "?"); sameEndpoint(uri, route.URI) {
				return true
			}
		}
	}
	return false
}

type goFunction struct {
	sourceRef
	calls map[string]bool
	uses  map[string]bool
}

func inspectFunction(f goSource, fn *ast.FuncDecl) goFunction {
	result := goFunction{f.ref(handlerName(fn), fn), map[string]bool{}, map[string]bool{}}
	imports := project.Imports(f.File)
	for n := range ast.Preorder(fn) {
		switch expr := n.(type) {
		case *ast.CallExpr:
			fun := expr.Fun
			switch x := fun.(type) {
			case *ast.IndexExpr:
				fun = x.X
			case *ast.IndexListExpr:
				fun = x.X
			}
			if id, ok := fun.(*ast.Ident); ok {
				result.calls[id.Name] = true
			}
		case *ast.SelectorExpr:
			pkg := project.SelectorPackage(expr.X, imports)
			if path.Base(pkg) == "models" || path.Base(pkg) == "requests" {
				result.uses[pkg+"."+expr.Sel.Name] = true
			}
		}
	}
	return result
}

// Follow direct calls to functions in the handler package. Shared queries often
// connect a list handler to an export without sharing the HTTP route.
func (s *Source) relatedGo(info *relatedInfo, route routeInfo, roots []string) {
	dir := path.Dir(route.Source.Path)
	_, name := handlerParts(route.Handler)
	var funcs []goFunction
	var target goFunction
	s.goFiles(dir, func(name string) bool {
		return path.Dir(name) == dir && isGoSource(name)
	}, func(f goSource) {
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				item := inspectFunction(f, fn)
				if item.Name == name {
					target = item
				} else {
					funcs = append(funcs, item)
				}
			}
		}
	})
	if target.Name == "" {
		s.Report.Warn("handler_source_unavailable", route.Source.Path, "Cannot inspect "+name)
		return
	}
	for _, fn := range funcs {
		if !target.calls[fn.Name] {
			continue
		}
		helper := helperInfo{sourceRef: fn.sourceRef}
		for _, other := range funcs {
			if other.calls[fn.Name] && other.Name != fn.Name {
				helper.OtherCallers = append(helper.OtherCallers, other.sourceRef)
			}
		}
		info.Helpers = append(info.Helpers, helper)
		for symbol := range fn.uses {
			target.uses[symbol] = true
		}
	}
	for _, root := range roots {
		for _, model := range s.Models(root) {
			if target.references(model.sourceRef) {
				info.Models = append(info.Models, model)
			}
		}
		s.goFiles(path.Join(root, "handlers/requests"), isGoSource, func(f goSource) {
			for _, decl := range f.Decls {
				switch d := decl.(type) {
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						if t, ok := spec.(*ast.TypeSpec); ok && target.references(f.ref(t.Name.Name, t)) {
							info.Requests = append(info.Requests, f.ref(t.Name.Name, t))
						}
					}
				case *ast.FuncDecl:
					if d.Recv == nil && target.references(f.ref(d.Name.Name, d)) {
						info.Requests = append(info.Requests, f.ref(d.Name.Name, d))
					}
				}
			}
		})
	}
}

func (fn goFunction) references(ref sourceRef) bool {
	suffix := "/" + path.Dir(ref.Path) + "." + ref.Name
	for symbol := range fn.uses {
		if !strings.HasPrefix(suffix, "/plugins/") && strings.Contains("/"+symbol, "/plugins/") {
			continue
		}
		if strings.HasSuffix("/"+symbol, suffix) {
			return true
		}
	}
	return false
}

// Match full segments so /posts never picks up /posts/export or /posts-archive.
func sameEndpoint(value, uri string) bool {
	if !strings.HasPrefix(value, "/") {
		return false
	}
	a, b := strings.Split(value, "/"), strings.Split(uri, "/")
	return slices.EqualFunc(a, b, func(v, segment string) bool {
		if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
			return strings.HasPrefix(v, "${") && strings.HasSuffix(v, "}") || v == "%d" || v == "%s" || v == segment
		}
		return v == segment
	})
}
