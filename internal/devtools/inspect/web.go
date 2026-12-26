package inspect

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.laravel.com/str"

	"go.catchadmin.com/catchadmin/plugin"
)

type WebFile struct {
	Path, Text string
}

func (f WebFile) Line(offset int) int { return 1 + strings.Count(f.Text[:offset], "\n") }

func (f WebFile) ref(name string, offset int) sourceRef {
	return sourceRef{name, f.Path, f.Line(offset)}
}

func (s *Source) WebFiles(roots []string) []WebFile {
	var files []WebFile
	for _, root := range roots {
		dirs := []string{path.Join(root, "web")}
		if root == "." {
			dirs = []string{"web/src", "frontend/src", "src", "web/components", "web/pages"}
		}
		for _, dir := range dirs {
			s.files(dir, func(name string) bool {
				return path.Ext(name) == ".vue" || path.Ext(name) == ".ts" && !strings.HasSuffix(name, ".d.ts")
			}, func(name string, data []byte) {
				files = append(files, WebFile{name, string(data)})
			})
		}
	}
	return files
}

type componentInfo struct {
	sourceRef
	Declarations []sourceRef `json:"declarations"`
	Usages       []sourceRef `json:"usages"`
}

var (
	vueName        = regexp.MustCompile(`\bdefineOptions\s*\(\s*\{\s*name\s*:\s*['"]([\w-]+)['"]`)
	vueDeclaration = regexp.MustCompile(`\bdefine(Props|Emits|Slots|Model|Expose)\b`)
	vueTag         = regexp.MustCompile(`<([\w-]+)[\s/>]`)
	vueImport      = regexp.MustCompile(`\bimport\s+(\w+)\s*(?:,\s*\{[^}]*\})?\s+from\s*['"]([^'"]+)['"]`)
)

func (s *Source) inspectComponent(q *Query, entries []plugin.Entry) {
	files := s.WebFiles(sourceRoots(entries, q.Plugin == ""))
	var matches []componentInfo
	for _, f := range files {
		if !strings.HasSuffix(f.Path, ".vue") || !strings.Contains(f.Path, "/components/") {
			continue
		}
		name := strings.TrimSuffix(path.Base(f.Path), ".vue")
		if name == "index" {
			name = path.Base(path.Dir(f.Path))
		}
		ref := f.ref(str.Studly(name), 0)
		if match := vueName.FindStringSubmatchIndex(f.Text); match != nil {
			ref = f.ref(f.Text[match[2]:match[3]], match[0])
		}
		if str.Kebab(ref.Name) != str.Kebab(q.Component) && str.Kebab(name) != str.Kebab(q.Component) {
			continue
		}
		c := componentInfo{sourceRef: ref}
		for _, pos := range vueDeclaration.FindAllStringIndex(f.Text, -1) {
			c.Declarations = append(c.Declarations, f.ref(f.Text[pos[0]:pos[1]], pos[0]))
		}
		for _, caller := range files {
			if caller.Path == f.Path || path.Ext(caller.Path) != ".vue" {
				continue
			}
			if use, ok := caller.componentUsage(ref); ok {
				c.Usages = append(c.Usages, use)
			}
		}
		matches = append(matches, c)
	}
	if len(matches) == 0 {
		s.Report.Fail("unknown_component", "", "No matching Vue component: "+q.Component)
	}
	s.Report.Data = struct {
		Basis      string          `json:"basis"`
		Components []componentInfo `json:"components"`
	}{"static_candidates", matches}
}

func (f WebFile) componentUsage(component sourceRef) (sourceRef, bool) {
	name := component.Name
	for _, match := range vueImport.FindAllStringSubmatch(f.Text, -1) {
		if f.Imports(match[2], component.Path) {
			name = match[1]
			break
		}
		if match[1] == name {
			return sourceRef{}, false
		}
	}
	kebab := str.Kebab(name)
	for _, match := range vueTag.FindAllStringSubmatchIndex(f.Text, -1) {
		if tag := f.Text[match[2]:match[3]]; tag == name || tag == kebab {
			return f.ref(tag, match[0]), true
		}
	}
	return sourceRef{}, false
}

func (f WebFile) Imports(specifier, target string) bool {
	base := strings.TrimSuffix(target, path.Ext(target))
	specifier = strings.TrimSuffix(specifier, path.Ext(target))
	if strings.HasPrefix(specifier, "@/") {
		for _, root := range []string{"frontend/src/", "web/src/", "src/", "web/"} {
			if rel, ok := strings.CutPrefix(base, root); ok {
				base = rel
				break
			}
		}
		specifier = strings.TrimPrefix(specifier, "@/")
	} else if strings.HasPrefix(specifier, ".") {
		specifier = path.Join(path.Dir(f.Path), specifier)
	}
	return specifier == base || specifier+"/index" == base
}

// Recognize the host request helpers and the generated CRUD template. Resolve
// named imports by module as exported names such as "list" are reused.
var (
	tsExport  = regexp.MustCompile(`(?m)^[ \t]*export\s+(?:async\s+)?(?:function|const)\s+(\w+)`)
	tsRequest = regexp.MustCompile(`\.(page|get|post|put|patch|del|delete)\s*(?:<[^()]*>)?\s*\(\s*\{\s*url\s*(?::\s*['"\x60]([^'"\x60]+)['"\x60])?\s*[,}]`)
	tsURL     = regexp.MustCompile(`(?m)^[ \t]*const\s+url\s*=\s*['"\x60]([^'"\x60]+)['"\x60]`)
	tsImport  = regexp.MustCompile(`\bimport\s*\{([^}]*)\}\s*from\s*['"]([^'"]+)['"]`)
)

func (s *Source) relatedWeb(info *relatedInfo, route routeInfo, prefix string, roots []string) {
	files := s.WebFiles(roots)
	uri := route.URI
	if relative, ok := strings.CutPrefix(uri, "/"+strings.Trim(prefix, "/")+"/"); ok {
		uri = "/" + relative
	}
	for _, f := range files {
		if path.Ext(f.Path) != ".ts" || !strings.Contains(f.Text, "url") {
			continue
		}
		exports := tsExport.FindAllStringSubmatchIndex(f.Text, -1)
		if len(exports) == 0 {
			continue
		}
		base := ""
		if m := tsURL.FindStringSubmatch(f.Text[:exports[0][0]]); m != nil {
			base = m[1]
		}
		for i, pos := range exports {
			end := len(f.Text)
			if i+1 < len(exports) {
				end = exports[i+1][0]
			}
			body := f.Text[pos[0]:end]
			if !matchesRequest(body, base, route.Methods, uri, route.URI) {
				continue
			}
			api := f.ref(f.Text[pos[2]:pos[3]], pos[0])
			info.API = append(info.API, api)
			for _, caller := range files {
				if use, ok := caller.apiUsage(api); ok {
					info.Callers = append(info.Callers, use)
				}
			}
		}
	}
}

func matchesRequest(body, base string, methods []string, uri, full string) bool {
	if m := tsURL.FindStringSubmatch(body); m != nil {
		base = m[1]
	}
	for _, m := range tsRequest.FindAllStringSubmatch(body, -1) {
		method := strings.ToUpper(m[1])
		switch method {
		case "PAGE":
			method = "GET"
		case "DEL":
			method = "DELETE"
		}
		url := cmp.Or(m[2], base)
		if base != "" {
			url = strings.ReplaceAll(url, "${url}", base)
		}
		url, _, _ = strings.Cut(url, "?")
		if slices.Contains(methods, method) && (sameEndpoint(url, uri) || sameEndpoint(url, full)) {
			return true
		}
	}
	return false
}

func (f WebFile) apiUsage(api sourceRef) (sourceRef, bool) {
	if !strings.Contains(f.Text, api.Name) {
		return sourceRef{}, false
	}
	for _, match := range tsImport.FindAllStringSubmatchIndex(f.Text, -1) {
		if !f.Imports(f.Text[match[4]:match[5]], api.Path) {
			continue
		}
		for _, item := range strings.Split(f.Text[match[2]:match[3]], ",") {
			name, alias, _ := strings.Cut(strings.TrimSpace(item), " as ")
			if name != api.Name {
				continue
			}
			use := regexp.MustCompile(`\b` + regexp.QuoteMeta(cmp.Or(alias, name)) + `\b`)
			if pos := use.FindStringIndex(f.Text[match[1]:]); pos != nil {
				return f.ref(name, match[1]+pos[0]), true
			}
		}
	}
	return sourceRef{}, false
}
