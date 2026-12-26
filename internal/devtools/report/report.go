// Package report collects command results and applies reviewed project changes.
package report

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"

	"go.laravel.com/console"
)

// Report collects diagnostics and planned file changes for a single command.
type Report struct {
	Command string   `json:"command"`
	DryRun  bool     `json:"dry_run"`
	Files   []Change `json:"files"`
	Issues  []Issue  `json:"issues"`
	Data    any      `json:"data,omitzero"`
}

type Issue struct {
	Level      string `json:"level"`
	Code       string `json:"code"`
	Path       string `json:"path,omitempty"`
	Message    string `json:"message"`
	Line       int    `json:"line,omitzero"`
	Column     int    `json:"column,omitzero"`
	Suggestion string `json:"suggestion,omitempty"`
	Route      string `json:"route,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

func (r *Report) Fail(code, path, message string) {
	r.Issues = append(r.Issues, Issue{Level: "error", Code: code, Path: path, Message: message})
}

func (r *Report) Warn(code, path, message string) {
	r.Issues = append(r.Issues, Issue{Level: "warning", Code: code, Path: path, Message: message})
}

func (r *Report) Failed() bool {
	return slices.ContainsFunc(r.Issues, func(i Issue) bool { return i.Level == "error" })
}

func (r *Report) Print(c *console.Console, machine bool) error {
	slices.SortFunc(r.Issues, func(a, b Issue) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column), cmp.Compare(a.Code, b.Code), cmp.Compare(a.Message, b.Message))
	})
	if machine {
		if err := json.MarshalWrite(c.Stdout(), r, json.Deterministic(true)); err != nil {
			return err
		}
		c.NewLine()
	} else {
		if r.Data != nil {
			data, err := PrettyJSON(r.Data)
			if err != nil {
				return err
			}
			c.Line(string(data))
		}
		for _, f := range r.Files {
			c.Linef("%-10s %s", f.Action, f.Path)
		}
		for _, i := range r.Issues {
			if i.Line > 0 {
				c.Linef("%s %s %s:%d %s", i.Level, i.Code, i.Path, i.Line, i.Message)
			} else {
				c.Linef("%s %s %s %s", i.Level, i.Code, i.Path, i.Message)
			}
			if i.Suggestion != "" {
				c.Line("  " + i.Suggestion)
			}
		}
		if len(r.Issues) == 0 && len(r.Files) == 0 && r.Data == nil {
			c.Line("OK")
		}
	}
	if r.Failed() {
		return console.Exit(1)
	}
	return nil
}

func PrettyJSON(v any) ([]byte, error) {
	return json.Marshal(v, json.Deterministic(true), jsontext.WithIndent("  "))
}
