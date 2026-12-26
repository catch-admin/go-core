package verify

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"

	"go.laravel.com/db"
	dbschema "go.laravel.com/schema"

	"go.catchadmin.com/catchadmin/internal/devtools/contract"
	"go.catchadmin.com/catchadmin/internal/devtools/inspect"
	"go.catchadmin.com/catchadmin/internal/devtools/project"
	"go.catchadmin.com/catchadmin/internal/devtools/report"
)

type verification struct {
	Status string       `json:"status"`
	Steps  []verifyStep `json:"steps"`
}

type verifyStep struct {
	Name         string   `json:"name"`
	Dir          string   `json:"dir"`
	Command      []string `json:"command,omitempty"`
	Status       string   `json:"status"`
	Reason       string   `json:"reason,omitempty"`
	Tests        int      `json:"tests,omitzero"`
	SkippedTests int      `json:"skipped_tests,omitzero"`
}

func (v *verification) step(name, dir string, args ...string) *verifyStep {
	v.Steps = append(v.Steps, verifyStep{Name: name, Dir: dir, Command: args, Status: "planned"})
	return &v.Steps[len(v.Steps)-1]
}

func (step *verifyStep) skip(reason string) {
	step.Status, step.Reason = "skipped", reason
}

func (step *verifyStep) finish(issues []report.Issue) {
	step.Status = "passed"
	for _, i := range issues {
		if i.Level == "error" {
			step.Status = "failed"
			return
		}
		step.Status = "partial"
	}
}

func (check *Check) runVerification(ctx context.Context, root string, contracts []contract.Plugin, r *report.Report) *verification {
	v := &verification{Status: "failed"}
	if os.Getenv("CATCHADMIN_VERIFY_RUNNING") == "1" && !r.DryRun {
		r.Fail("recursive_verification", "", "A verification subprocess cannot start another verification.")
		return v
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		r.Fail("source_unavailable", "", "Cannot open the host project.")
		return v
	}
	defer dir.Close()
	src := &inspect.Source{FS: dir.FS(), Report: r}
	v.step("contracts", ".").finish(r.Issues)
	for _, item := range contracts {
		base := path.Join("plugins", item.Entry.Manifest.ID)
		before := len(r.Issues)
		step := v.step("permissions", base)
		check.verifyButtons(src, base)
		step.finish(r.Issues[before:])

		step = v.step("api_types", base)
		verifyTypes(src, step, item)
		step = v.step("database", base)
		if !r.DryRun {
			verifySchema(ctx, src, step, item)
		}
	}
	v.planGo(dir, check.Plugin)
	v.planFrontend(dir, r, check.Plugin == "")
	if !r.DryRun {
		for i := range v.Steps {
			step := &v.Steps[i]
			if len(step.Command) > 0 {
				step.run(ctx, root, check.Env, r)
			}
		}
	}
	v.Status = "passed"
	for _, step := range v.Steps {
		if step.Status == "partial" || step.Status == "skipped" || step.SkippedTests > 0 {
			v.Status = "partial"
		}
	}
	if r.DryRun {
		v.Status = "planned"
	}
	if r.Failed() {
		v.Status = "failed"
	}
	return v
}

func (v *verification) planGo(root *os.Root, id string) {
	host := project.HasFile(root, "go.mod")
	separate := project.HasFile(root, "plugins/go.mod")
	if host {
		v.step("go_build", ".", "go", "build", "-o", os.DevNull, "./...")
	} else {
		v.step("go_build", ".").skip("No host go.mod.")
	}
	check := func(dir, pattern string) {
		v.step("go_vet", dir, "go", "vet", pattern)
		v.step("go_test", dir, "go", "test", "-count=1", "-fullpath", "-json", pattern)
	}
	if id == "" && host {
		check(".", "./...")
	}
	if id == "" && project.HasFile(root, "core/go.mod") {
		check("core", "./...")
	}
	if separate {
		check("plugins", "./"+path.Join(id, "..."))
	} else if host && id != "" {
		check(".", "./"+path.Join("plugins", id, "..."))
	} else if !host {
		v.step("go_test", "plugins").skip("No Go module available for plugin tests.")
	}
}

var bundledTypecheck = regexp.MustCompile(`(?:^|\s|&)(?:vue-)?tsc\s+--noEmit\b`)

func (v *verification) planFrontend(root *os.Root, r *report.Report, full bool) {
	found := false
	for _, dir := range []string{"web", "frontend", "."} {
		if dir == "." && found || !project.HasFile(root, path.Join(dir, "package.json")) {
			continue
		}
		found = true
		manager, scripts := project.FrontendScripts(root, dir, r)
		if manager == "" {
			v.step("frontend", dir).skip("Cannot determine the frontend package manager or scripts.")
			continue
		}
		script := ""
		for _, name := range []string{"typecheck", "type-check", "types:check"} {
			if strings.TrimSpace(scripts[name]) != "" {
				script = name
				break
			}
		}
		build := "frontend_build"
		switch {
		case script != "":
			v.step("typecheck", dir, manager, "run", script)
		case bundledTypecheck.MatchString(scripts["build"]):
			build = "typecheck_and_build"
		default:
			v.step("typecheck", dir).skip("No declared TypeScript check.")
		}
		if strings.TrimSpace(scripts["build"]) != "" {
			v.step(build, dir, manager, "run", "build")
		} else {
			v.step(build, dir).skip("No build script.")
		}
		if full && strings.TrimSpace(scripts["test:access"]) != "" {
			v.step("frontend_test", dir, manager, "run", "test:access")
		}
		if full && strings.TrimSpace(scripts["lint"]) != "" {
			v.step("frontend_lint", dir, manager, "run", "lint")
		}
	}
	if !found {
		v.step("frontend", ".").skip("No frontend package.json.")
	}
}

var actionUse = regexp.MustCompile(`\bhasAction\s*\(\s*['"]([\w.-]+)['"]\s*\)`)

func (check *Check) verifyButtons(s *inspect.Source, dir string) {
	for _, f := range s.WebFiles([]string{dir}) {
		for _, m := range actionUse.FindAllStringSubmatchIndex(f.Text, -1) {
			key := f.Text[m[2]:m[3]]
			if check.Catalog.PermissionOwner(key) == "" {
				s.Report.Issues = append(s.Report.Issues, report.Issue{Level: "error", Code: "unknown_button_permission", Path: f.Path, Line: f.Line(m[0]),
					Message: "Undeclared hasAction key: " + key, Suggestion: "Check the action key against Manifest.Permissions."})
			}
		}
	}
}

// Skip comments and quoted text. Only imports and re-exports capture a module path.
var moduleImport = regexp.MustCompile(
	`(?s)/\*.*?\*/|//[^\n]*|<!--.*?-->|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|` +
		"`(?:\\\\.|[^`\\\\])*`|" +
		`\b(?:import\s*\(?|(?:import|export)\b\s*(?:type\b\s*)?(?:[\w$]+\s*,\s*)?` +
		`(?:\{[^}]*\}|\*(?:\s+as\s+\w+)?|\w+)\s*from)\s*['"]([^'"\r\n]+)['"]`)

// A plugin can opt into generated types simply by importing its own file.
func checkMissingTypes(s *inspect.Source, dir, name, id string) bool {
	for _, f := range s.WebFiles([]string{dir}) {
		for _, m := range moduleImport.FindAllStringSubmatch(f.Text, -1) {
			if m[1] != "" && f.Imports(m[1], name) {
				s.Report.Issues = append(s.Report.Issues, report.Issue{Level: "error", Code: "api_types_missing", Path: name,
					Message: f.Path + " imports missing API types.", Suggestion: "Run go run . catch:gen:types --plugin=" + id + " --json"})
				return true
			}
		}
	}
	return false
}

func verifyTypes(s *inspect.Source, step *verifyStep, item contract.Plugin) {
	name := path.Join(step.Dir, "web/types/api.generated.ts")
	r := s.Report
	before := len(r.Issues)
	current, err := fs.ReadFile(s.FS, name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if !checkMissingTypes(s, step.Dir, name, item.Entry.Manifest.ID) {
			step.skip("No generated API types to compare at " + name)
			return
		}
	case err != nil:
		r.Fail("types_unreadable", name, "Cannot read generated types.")
	case !bytes.Equal(current, item.TypeScript()):
		r.Issues = append(r.Issues, report.Issue{Level: "error", Code: "api_types_stale", Path: name, Message: "Generated types differ from the current route contracts.",
			Suggestion: "Preview laravel catch:gen:types --plugin=" + item.Entry.Manifest.ID + " --dry-run --json and review the changes before regenerating."})
	}
	step.finish(r.Issues[before:])
}

// Status and schema metadata are read-only. Verification must never migrate the host.
func verifySchema(ctx context.Context, s *inspect.Source, step *verifyStep, item contract.Plugin) {
	r := s.Report
	before := len(r.Issues)
	models := s.Models(step.Dir)
	migrations := item.Entry.Plugin.Migrations
	if len(models) == 0 && len(migrations) == 0 && len(r.Issues) == before {
		step.skip("No plugin models or migrations found.")
		return
	}
	conn := db.From(ctx)
	if conn == nil {
		step.skip("No default database connection.")
		return
	}
	if len(migrations) > 0 {
		statuses, err := (db.Migrator{DB: conn, Migrations: migrations}).Status(ctx)
		if err != nil {
			r.Fail("migration_status_unavailable", step.Dir, "Cannot read registered migration status.")
		}
		for _, m := range statuses {
			if m.Registered && m.Batch == 0 {
				r.Issues = append(r.Issues, report.Issue{Level: "error", Code: "migration_pending", Path: path.Join(step.Dir, "database/migrations"),
					Message: "Pending migration: " + m.Name, Suggestion: "Review the selected connection and migration status with laravel migrate:status."})
			}
		}
	}
	for _, model := range models {
		if !project.ValidColumn(model.Table) {
			r.Warn("model_table_unverified", model.Path, "Cannot resolve a static table for "+model.Name)
			continue
		}
		exists, err := dbschema.HasTable(ctx, model.Table)
		if err != nil {
			r.Fail("schema_unavailable", model.Path, "Cannot inspect table "+model.Table)
			continue
		}
		if !exists {
			r.Issues = append(r.Issues, report.Issue{Level: "error", Code: "model_table_missing", Path: model.Path, Line: model.Line,
				Message: "Missing table: " + model.Table, Suggestion: "Check TableName and the plugin migrations."})
			continue
		}
		columns, err := dbschema.Columns(ctx, model.Table)
		if err != nil {
			r.Fail("schema_unavailable", model.Path, "Cannot read columns for "+model.Table)
			continue
		}
		known := map[string]bool{}
		for _, column := range columns {
			known[column.Name] = true
		}
		for _, field := range model.Fields {
			if field.Column != "" && !known[field.Column] {
				r.Issues = append(r.Issues, report.Issue{Level: "error", Code: "model_column_missing", Path: model.Path, Line: field.Line,
					Message:    model.Name + "." + field.Name + " maps to missing column " + model.Table + "." + field.Column,
					Suggestion: "Check the db tag, selected database and migrations for this column."})
			}
		}
	}
	step.finish(r.Issues[before:])
}
