package inspect

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"strings"

	"go.catchadmin.com/catchadmin/internal/devtools/project"
)

func EntryFile(root, id string) string {
	file := path.Join("plugins", id, "plugin.go")
	if info, err := os.Stat(filepath.Join(root, file)); err == nil && info.Mode().IsRegular() {
		return file
	}
	return ""
}

type handlerSource struct {
	Path          string `json:"path"`
	Line          int    `json:"line"`
	Authorization bool   `json:"authorization,omitempty"`
}

// HandlerIndex indexes each handler package once per command, as its routes are selected.
type HandlerIndex map[string]map[string]handlerSource

func handlerParts(handler string) (string, string) {
	if relative, ok := strings.CutPrefix(handler, project.CoreModule+"/"); ok {
		handler = "core/" + relative
	} else if !strings.HasPrefix(handler, "plugins/") {
		return "", ""
	}
	pkg, symbol, _ := strings.Cut(path.Base(handler), ".")
	name, _, _ := strings.Cut(symbol, "[")
	if receiver, ok := strings.CutPrefix(name, "(*"); ok {
		name = strings.Replace(receiver, ").", ".", 1)
	}
	return path.Join(path.Dir(handler), pkg), name
}

func (s HandlerIndex) Handler(root, handler string) handlerSource {
	dir, name := handlerParts(handler)
	if dir == "" {
		return handlerSource{}
	}
	if s[dir] == nil {
		s[dir] = packageSources(root, dir)
	}
	return s[dir][name]
}

func packageSources(root, dir string) map[string]handlerSource {
	index := make(map[string]handlerSource)
	files, _ := os.ReadDir(filepath.Join(root, dir))
	fset := token.NewFileSet()
	for _, file := range files {
		if !isGoSource(file.Name()) {
			continue
		}
		source := path.Join(dir, file.Name())
		f, err := parser.ParseFile(fset, filepath.Join(root, source), nil, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !fn.Name.IsExported() {
				continue
			}
			name := handlerName(fn)
			index[name] = handlerSource{Path: source, Line: fset.Position(fn.Pos()).Line, Authorization: checksAuthorization(fn)}
		}
	}
	return index
}

func handlerName(fn *ast.FuncDecl) string {
	if fn.Recv == nil {
		return fn.Name.Name
	}
	receiver := fn.Recv.List[0].Type
	if ptr, ok := receiver.(*ast.StarExpr); ok {
		receiver = ptr.X
	}
	if id, ok := receiver.(*ast.Ident); ok {
		return id.Name + "." + fn.Name.Name
	}
	return ""
}

func checksAuthorization(fn *ast.FuncDecl) bool {
	for call := range ast.Preorder(fn) {
		if selector, ok := call.(*ast.SelectorExpr); ok {
			switch selector.Sel.Name {
			case "Authorize", "Allows", "RequireSuperAdmin":
				return true
			}
		}
	}
	return false
}
