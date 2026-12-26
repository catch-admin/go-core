package inspect

import (
	"context"
	"encoding/json/v2"
	"go/ast"
	"go/doc"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.catchadmin.com/catchadmin/internal/devtools/project"
	"go.catchadmin.com/catchadmin/plugin"
)

type coreAPI struct {
	Package  string       `json:"package"`
	Import   string       `json:"import_path"`
	Version  string       `json:"module_version,omitempty"`
	Core     string       `json:"core"`
	Doc      string       `json:"doc,omitempty"`
	Symbols  []apiSymbol  `json:"symbols"`
	Examples []apiExample `json:"examples"`
}

type apiSymbol struct {
	sourceRef
	Kind       string      `json:"kind"`
	Signature  string      `json:"signature"`
	Doc        string      `json:"doc,omitempty"`
	UsageCount int         `json:"usage_count"`
	Usages     []sourceRef `json:"usages,omitempty"`
}

type apiExample struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Code string `json:"code"`
}

var apiSelector = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[A-Z]\w*){0,2}$`)

func (s *Source) inspectAPI(ctx context.Context, root, selector string, roots []string) {
	pkg, symbol, _ := strings.Cut(selector, ".")
	if !apiSelector.MatchString(selector) || pkg == "internal" || pkg == "tests" {
		s.Report.Fail("invalid_api", "", "Use a public Core package or symbol, e.g. resource, resource.Paginate or resource.Table.Detail.")
		return
	}
	api := coreAPI{Import: project.CoreModule, Core: plugin.ContractVersion}
	if pkg != "core" {
		api.Import += "/" + pkg
	}
	// Ask the host Go toolchain to resolve go.work, replace directives, the
	// module cache and build constraints. Never fetch a package on discovery.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "list", "-find", "-json", api.Import)
	cmd.Dir = root
	cmd.Env = append(cmd.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local")
	var info struct {
		Dir     string
		GoFiles []string
		Module  struct {
			Path, Version string
			Replace       *struct{ Version string }
		}
	}
	output, err := cmd.Output()
	if err != nil || json.Unmarshal(output, &info) != nil || info.Module.Path != project.CoreModule || len(info.GoFiles) == 0 {
		s.Report.Fail("api_unavailable", "", "Cannot resolve "+api.Import+" locally. Check the package name and run go list -find "+api.Import+" in the host.")
		return
	}
	api.Version = info.Module.Version
	if info.Module.Replace != nil {
		api.Version = info.Module.Replace.Version
	}
	moduleDir := info.Dir
	if pkg != "core" {
		moduleDir = filepath.Dir(info.Dir)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, file := range info.GoFiles {
		name := filepath.Join(info.Dir, file)
		f, err := parser.ParseFile(fset, name, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			s.Report.Fail("api_source_invalid", file, "Cannot read installed Go source.")
			return
		}
		files = append(files, f)
	}
	p, err := doc.NewFromFiles(fset, files, api.Import)
	if err != nil {
		s.Report.Fail("api_source_invalid", "", "Cannot read public declarations for "+api.Import)
		return
	}
	api.Package, api.Doc = p.Name, p.Doc
	api.declarations(fset, moduleDir, p, symbol)
	if len(api.Symbols) == 0 {
		s.Report.Fail("unknown_api", "", "No matching exported symbol: "+selector)
		return
	}
	api.examples(moduleDir, symbol)
	s.apiUsages(&api, roots, p)
	s.Report.Data = struct {
		API coreAPI `json:"api"`
	}{api}
}

// go/doc removes private struct fields and function bodies before formatting.
func (a *coreAPI) declarations(fset *token.FileSet, dir string, pkg *doc.Package, filter string) {
	add := func(name, kind, comment string, decl ast.Decl) {
		if filter != "" && name != filter && !strings.HasPrefix(name, filter+".") {
			return
		}
		var sig strings.Builder
		if format.Node(&sig, fset, decl) != nil {
			return
		}
		pos := fset.PositionFor(decl.Pos(), false)
		file, _ := filepath.Rel(dir, pos.Filename)
		a.Symbols = append(a.Symbols, apiSymbol{sourceRef: sourceRef{name, filepath.ToSlash(file), pos.Line}, Kind: kind, Signature: sig.String(), Doc: strings.TrimSpace(comment)})
	}
	values := func(list []*doc.Value) {
		for _, group := range list {
			for _, spec := range group.Decl.Specs {
				value := spec.(*ast.ValueSpec)
				decl := group.Decl
				if len(value.Values) > 0 && len(decl.Specs) > 1 {
					decl = &ast.GenDecl{TokPos: spec.Pos(), Tok: decl.Tok, Specs: []ast.Spec{spec}}
				}
				for _, id := range value.Names {
					if id.IsExported() {
						add(id.Name, decl.Tok.String(), group.Doc, decl)
					}
				}
			}
		}
	}
	funcs := func(list []*doc.Func) {
		for _, fn := range list {
			add(fn.Name, "func", fn.Doc, fn.Decl)
		}
	}
	funcs(pkg.Funcs)
	values(pkg.Consts)
	values(pkg.Vars)
	for _, t := range pkg.Types {
		add(t.Name, "type", t.Doc, t.Decl)
		values(t.Consts)
		values(t.Vars)
		funcs(t.Funcs)
		for _, m := range t.Methods {
			add(t.Name+"."+m.Name, "method", m.Doc, m.Decl)
		}
	}
	slices.SortFunc(a.Symbols, func(x, y apiSymbol) int { return strings.Compare(x.Name, y.Name) })
}

// Use examples from the matching module's guides, not a second API catalogue.
var goExamples = regexp.MustCompile("(?ms)^```go\\r?\\n(.*?)^```|`([^`\\n]+)`")

func (a *coreAPI) examples(dir, filter string) {
	files, _ := filepath.Glob(filepath.Join(dir, "docs", "*.md"))
	needle := regexp.MustCompile(`\b` + regexp.QuoteMeta(a.Package) + `\.` + regexp.QuoteMeta(filter) + `\b`)
	var inline []apiExample
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		text := string(data)
		for _, m := range goExamples.FindAllStringSubmatchIndex(text, -1) {
			start, end := m[2], m[3]
			block := start >= 0
			if !block {
				start, end = m[4], m[5]
			}
			code := strings.TrimSpace(text[start:end])
			if !needle.MatchString(code) {
				continue
			}
			example := apiExample{"docs/" + filepath.Base(name), 1 + strings.Count(text[:start], "\n"), code}
			if block {
				a.Examples = append(a.Examples, example)
				if len(a.Examples) == 3 {
					return
				}
			} else if len(inline) < 3 && strings.Contains(code, "(") {
				inline = append(inline, example)
			}
		}
	}
	if len(a.Examples) == 0 {
		a.Examples = inline
	}
}

func (s *Source) apiUsages(api *coreAPI, roots []string, pkg *doc.Package) {
	symbols := map[string]*apiSymbol{}
	for i := range api.Symbols {
		symbols[api.Symbols[i].Name] = &api.Symbols[i]
	}
	receivers := map[string]string{}
	for _, t := range pkg.Types {
		receivers[t.Name] = t.Name
		for _, group := range slices.Concat(t.Consts, t.Vars) {
			for _, name := range group.Names {
				receivers[name] = t.Name
			}
		}
	}
	visit := func(f goSource) {
		imports := map[string]string{}
		for _, spec := range f.Imports {
			if project.LiteralString(spec.Path) != api.Import {
				continue
			}
			name := api.Package
			if spec.Name != nil {
				name = spec.Name.Name
			}
			imports[name] = api.Import
		}
		if len(imports) == 0 {
			return
		}
		for node := range ast.Preorder(f.File) {
			sel, ok := node.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			name := sel.Sel.Name
			if project.SelectorPackage(sel.X, imports) != api.Import {
				receiver, ok := sel.X.(*ast.SelectorExpr)
				if !ok || project.SelectorPackage(receiver.X, imports) != api.Import {
					continue
				}
				name = receivers[receiver.Sel.Name] + "." + name
			}
			if sym := symbols[name]; sym != nil {
				sym.UsageCount++
				if len(sym.Usages) < 5 {
					sym.Usages = append(sym.Usages, f.ref(sym.Name, sel))
				}
			}
		}
	}
	for _, root := range roots {
		if root == "." {
			for _, dir := range []string{"bootstrap", "handlers", "models", "routes", "services", "commands", "jobs", "listeners"} {
				s.goFiles(dir, isGoSource, visit)
			}
		} else {
			s.goFiles(root, isGoSource, visit)
		}
	}
}
