package inspect

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"strings"

	"go.catchadmin.com/catchadmin/internal/devtools/report"
	"go.catchadmin.com/catchadmin/plugin"
)

// Source queries are scoped to the host, even when Core lives in the module cache.
type Source struct {
	FS     fs.FS
	Report *report.Report
}

type sourceRef struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Line int    `json:"line"`
}

func sourceRoots(entries []plugin.Entry, includeHost bool) []string {
	var roots []string
	if includeHost {
		roots = append(roots, ".")
	}
	for _, e := range entries {
		roots = append(roots, path.Join("plugins", e.Manifest.ID))
	}
	return roots
}

func (s *Source) files(dir string, accept func(string) bool, visit func(string, []byte)) {
	err := fs.WalkDir(s.FS, dir, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "vendor", "node_modules", "dist", "coverage", "testdata":
				return fs.SkipDir
			}
			if strings.HasPrefix(d.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !accept(file) {
			return nil
		}
		data, err := fs.ReadFile(s.FS, file)
		if err != nil {
			s.Report.Warn("source_unreadable", file, "Cannot read source file.")
			return nil
		}
		visit(file, data)
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.Report.Warn("source_unreadable", dir, "Cannot scan source directory.")
	}
}

type goSource struct {
	*ast.File
	path string
	fset *token.FileSet
}

func isGoTest(name string) bool {
	return strings.HasSuffix(name, "_test.go")
}

func isGoSource(name string) bool {
	return strings.HasSuffix(name, ".go") && !isGoTest(name)
}

func (s *Source) goFiles(dir string, accept func(string) bool, visit func(goSource)) {
	s.files(dir, accept, func(name string, data []byte) {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, data, parser.SkipObjectResolution)
		if err != nil {
			s.Report.Warn("source_parse_failed", name, "Cannot parse Go source.")
			return
		}
		visit(goSource{f, name, fset})
	})
}

func (f goSource) ref(name string, n ast.Node) sourceRef {
	return sourceRef{name, f.path, f.fset.PositionFor(n.Pos(), false).Line}
}
