package generator

import (
	"bytes"
	"embed"
	"text/template"

	"go.catchadmin.com/catchadmin/internal/devtools/report"
)

//go:embed templates/*/*.tmpl
var scaffolds embed.FS

type target struct{ src, path string }

func render(r *report.Report, kind, dir string, spec any, targets []target) {
	tpl, err := template.New(kind).Delims("[[", "]]").ParseFS(scaffolds, "templates/"+kind+"/*.tmpl")
	if err != nil {
		r.Fail("invalid_template", dir, err.Error())
		return
	}
	for _, file := range targets {
		var body bytes.Buffer
		if err := tpl.ExecuteTemplate(&body, file.src+".tmpl", spec); err != nil {
			r.Fail("invalid_template", dir+file.path, err.Error())
			return
		}
		r.Add(dir+file.path, body.Bytes())
	}
}
