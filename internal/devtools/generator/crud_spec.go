package generator

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"regexp"

	"go.laravel.com/str"

	"go.catchadmin.com/catchadmin/internal/devtools/project"
)

type crudSpec struct {
	Name       string      `json:"name"`
	Title      string      `json:"title"`
	Route      string      `json:"route"`
	Table      string      `json:"table"`
	Fields     []crudField `json:"fields"`
	Filters    []crudField `json:"-"`
	Editable   []crudField `json:"-"`
	CreateOnly []crudField `json:"-"`
	Preserved  []crudField `json:"-"`
	Features   struct {
		Pagination *bool `json:"pagination"`
		DeletedAt  bool  `json:"deletedAt"`
		Import     bool  `json:"import"`
		Export     bool  `json:"export"`
	} `json:"features"`

	Plugin    string `json:"-"`
	File      string `json:"-"`
	Page      string `json:"-"`
	Migration string `json:"-"`
}

type crudField struct {
	Name       string `json:"name"`
	Label      string `json:"label"`
	Type       string `json:"type"`
	Length     int    `json:"length"`
	Required   bool   `json:"required"`
	Search     string `json:"search"`
	Form       string `json:"form"`
	List       *bool  `json:"list"`
	Readable   *bool  `json:"readable"`
	Writable   *bool  `json:"writable"`
	CreateOnly bool   `json:"createOnly"`

	GoName  string `json:"-"`
	GoType  string `json:"-"`
	SQL     string `json:"-"`
	Initial string `json:"-"`
	Example string `json:"-"`
}

func (f crudField) Read() bool  { return f.Readable == nil || *f.Readable }
func (f crudField) Write() bool { return f.Writable == nil || *f.Writable }
func (f crudField) Show() bool  { return f.Read() && (f.List == nil || *f.List) }

var (
	resourceName = regexp.MustCompile(`^[A-Z][a-zA-Z0-9]*$`)
	routeSegment = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
)

func readCRUD(id, name, specPath string) (crudSpec, error) {
	s := crudSpec{Plugin: id}
	if !resourceName.MatchString(name) || name == "Resources" {
		return s, fmt.Errorf("expected a PascalCase resource name other than Resources, got %q", name)
	}
	if specPath == "" {
		s.Fields = []crudField{
			{Name: "title", Label: "标题", Type: "string", Required: true, Length: 200, Search: "like"},
			{Name: "status", Label: "状态", Type: "int", Search: "eq", Form: "switch"},
		}
	} else {
		data, err := os.ReadFile(specPath)
		if err != nil {
			return s, err
		}
		if err := json.Unmarshal(data, &s, json.RejectUnknownMembers(true)); err != nil {
			if field, ok := errors.AsType[*json.SemanticError](err); ok && field.JSONPointer == "/features/softDelete" {
				return s, errors.New("replace features.softDelete with features.deletedAt to reserve the deleted_at column only. Generated CRUD still deletes rows permanently")
			}
			return s, err
		}
	}
	if s.Name != "" && s.Name != name {
		return s, fmt.Errorf("spec name %q differs from resource %q", s.Name, name)
	}
	s.Name = name
	s.Title = cmp.Or(s.Title, name)
	s.Page = str.Kebab(name)
	s.File = str.Snake(name)
	s.Route = cmp.Or(s.Route, str.Plural(s.Page))
	s.Table = cmp.Or(s.Table, id+"_"+str.Plural(s.File))
	if !routeSegment.MatchString(s.Route) || !project.ValidColumn(s.Table) {
		return s, fmt.Errorf("use a kebab-case route and a snake_case table")
	}
	if s.Features.Import || s.Features.Export || (s.Features.Pagination != nil && !*s.Features.Pagination) {
		return s, fmt.Errorf("CRUD requires pagination and does not generate Excel actions")
	}
	used := map[string]bool{"Id": true, "CreatedAt": true, "UpdatedAt": true, "DeletedAt": true, "Model": true, "TableName": true, "Current": true, "Size": true, "Rules": true, "Apply": true}
	for i := range s.Fields {
		f := &s.Fields[i]
		f.GoName = str.Studly(f.Name)
		if !project.ValidColumn(f.Name) || str.Snake(f.GoName) != f.Name || used[f.GoName] {
			return s, fmt.Errorf("invalid, reserved or duplicate field %q", f.Name)
		}
		used[f.GoName] = true
		if err := f.prepare(); err != nil {
			return s, fmt.Errorf("%s: %w", f.Name, err)
		}
		if f.Search != "" {
			if f.GoName == "Page" || f.GoName == "PageParams" {
				return s, fmt.Errorf("search field %q conflicts with pagination", f.Name)
			}
			s.Filters = append(s.Filters, *f)
		}
		if f.CreateOnly {
			s.CreateOnly = append(s.CreateOnly, *f)
		} else if f.Write() {
			s.Editable = append(s.Editable, *f)
			if f.Sometimes() {
				s.Preserved = append(s.Preserved, *f)
			}
		}
	}
	if len(s.CreateOnly) > 0 && used[s.UpdateForm()] {
		return s, fmt.Errorf("field conflicts with embedded %s", s.UpdateForm())
	}
	if len(s.Editable) == 0 {
		return s, fmt.Errorf("provide at least one field writable on update")
	}
	return s, nil
}

func (f *crudField) prepare() error {
	f.Label = cmp.Or(f.Label, f.Name)
	if !f.Read() && (f.Search != "" || f.List != nil && *f.List) {
		return fmt.Errorf("hidden fields cannot be listed or filtered")
	}
	if !f.Write() && (f.Required || f.Form != "" || f.CreateOnly) {
		return fmt.Errorf("read-only fields cannot configure form input")
	}
	if f.Search != "" && f.Search != "eq" && f.Search != "like" {
		return fmt.Errorf("search must be eq or like")
	}
	if f.Length < 0 || ((f.Type != "string" && f.Type != "text") && (f.Length > 0 || f.Search == "like")) {
		return fmt.Errorf("length and like require a text field")
	}
	switch f.Type {
	case "string", "text":
		f.GoType, f.SQL, f.Initial, f.Example = "string", str.UpperFirst(f.Type), "''", `"A"`
		if f.Type == "string" {
			f.Length = cmp.Or(f.Length, 255)
		}
		f.Form = cmp.Or(f.Form, map[string]string{"string": "input", "text": "textarea"}[f.Type])
		if f.Form == "input" || f.Form == "textarea" {
			return nil
		}
	case "int":
		f.GoType, f.SQL, f.Initial, f.Example = "int32", "Integer", "0", "1"
		f.Form = cmp.Or(f.Form, "number")
		if f.Form == "switch" {
			f.Initial, f.Example = "1", "2"
			return nil
		}
		if f.Form == "number" {
			return nil
		}
	case "boolean":
		f.GoType, f.SQL, f.Initial, f.Example = "bool", "Boolean", "false", "true"
		f.Form = cmp.Or(f.Form, "switch")
		if f.Form == "switch" {
			return nil
		}
	default:
		return fmt.Errorf("unsupported field type %q", f.Type)
	}
	return fmt.Errorf("form %q is incompatible with %s", f.Form, f.Type)
}

func (f crudField) OptionalWriteOnly() bool {
	return f.Write() && !f.Read() && !f.Required && !f.CreateOnly
}

func (f crudField) Sometimes() bool {
	return f.Write() && !f.Required && (!f.CreateOnly || f.NumericSwitch())
}

func (s crudSpec) HasOptionalWriteOnly() bool {
	for _, field := range s.Preserved {
		if field.OptionalWriteOnly() {
			return true
		}
	}
	return false
}

func (s crudSpec) StoreForm() string {
	if len(s.CreateOnly) > 0 {
		return "Store" + s.Name
	}
	return s.Name + "Form"
}

func (s crudSpec) UpdateForm() string {
	if len(s.CreateOnly) > 0 {
		return "Update" + s.Name
	}
	return s.Name + "Form"
}

func (s crudSpec) Validation() bool {
	for _, f := range s.Fields {
		if f.Write() && (f.Required || f.Length > 0 || f.NumericSwitch()) {
			return true
		}
	}
	return false
}

func (f crudField) NumericSwitch() bool { return f.Type == "int" && f.Form == "switch" }
func (s crudSpec) Menu() string         { return str.UpperFirst(s.Plugin) + s.Name }
func (s crudSpec) Permission() string   { return s.Plugin + "." + s.Route }
