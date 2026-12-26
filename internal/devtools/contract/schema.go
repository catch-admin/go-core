package contract

import (
	"cmp"
	"go/token"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3gen"
	"go.laravel.com/web"

	"go.catchadmin.com/catchadmin/internal/devtools/project"
)

const schemaPrefix = "#/components/schemas/"

var typeSeparator = regexp.MustCompile(`[^a-zA-Z0-9]+`)

var coreTypePrefix = regexp.MustCompile(`(^|[\[*, ])` + regexp.QuoteMeta(project.CoreModule) + `([/.])`)
var pluginTypePrefix = regexp.MustCompile(`(^|[\[*, ])plugins/`)

type Operation struct {
	Definitions   openapi3.Schemas    `json:"definitions,omitempty"`
	Name          string              `json:"-"`
	Description   string              `json:"-"`
	Summary       string              `json:"-"`
	When          string              `json:"when,omitempty"`
	Query         *openapi3.Schema    `json:"query,omitzero"`
	Body          *openapi3.SchemaRef `json:"body,omitzero"`
	Response      *openapi3.SchemaRef `json:"response"`
	Page          bool                `json:"page,omitempty"`
	RequestMedia  string              `json:"request_media,omitempty"`
	ResponseMedia string              `json:"response_media,omitempty"`
}

func dereference(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

type schemaBuilder struct {
	definitions openapi3.Schemas
	parents     []reflect.Type
	request     bool
}

func (b schemaBuilder) schemaFor(t reflect.Type) *openapi3.SchemaRef {
	if t == nil {
		return nullSchema()
	}
	if t.Kind() == reflect.Interface {
		return openapi3.NewSchema().NewRef()
	}
	ref, err := openapi3gen.NewSchemaRefForValue(reflect.Zero(t).Interface(), nil,
		openapi3gen.UseAllExportedFields(),
		openapi3gen.CreateFieldNameGenerator(func(f reflect.StructField, _ string) string {
			return jsonField(f).name
		}),
		openapi3gen.SchemaCustomizer(customizeSchema),
	)
	if err != nil {
		return openapi3.NewSchema().NewRef()
	}
	return b.field(t, ref)
}

func (b schemaBuilder) field(t reflect.Type, ref *openapi3.SchemaRef) *openapi3.SchemaRef {
	if t.Kind() == reflect.Pointer {
		return nullable(b.field(t.Elem(), ref))
	}
	if t.PkgPath() == "" {
		return b.adapt(t, ref)
	}

	// Only recursive types need named components. Keep their published names stable.
	qualified := coreTypePrefix.ReplaceAllString(t.PkgPath()+"."+t.Name(), "${1}core$2")
	qualified = pluginTypePrefix.ReplaceAllString(qualified, "$1")
	name := routeTypeName(typeSeparator.ReplaceAllString(qualified, "."))
	if _, exists := b.definitions[name]; exists {
		return openapi3.NewSchemaRef(schemaPrefix+name, nil)
	}
	if slices.Contains(b.parents, t) {
		if b.definitions == nil {
			return openapi3.NewSchema().NewRef()
		}
		b.definitions[name] = nil
		return openapi3.NewSchemaRef(schemaPrefix+name, nil)
	}
	b.parents = append(b.parents, t)
	child := b.adapt(t, ref)
	if _, recursive := b.definitions[name]; recursive {
		b.definitions[name] = child
		return openapi3.NewSchemaRef(schemaPrefix+name, nil)
	}
	return child
}

func (b schemaBuilder) adapt(t reflect.Type, ref *openapi3.SchemaRef) *openapi3.SchemaRef {
	if ref == nil || ref.Value == nil {
		return openapi3.NewSchema().NewRef()
	}
	s := ref.Value
	switch {
	case t.Kind() == reflect.Array:
		// openapi3gen handles slices but skips fixed-size arrays.
		return arraySchema(b.schemaFor(t.Elem()))
	case s.Items != nil:
		s.Items = b.field(t.Elem(), s.Items)
	case s.AdditionalProperties.Schema != nil:
		s.AdditionalProperties.Schema = b.field(t.Elem(), s.AdditionalProperties.Schema)
	case sometimes(t), t.PkgPath() == "go.laravel.com/db" && strings.HasPrefix(t.Name(), "JSON["):
		f := t.Field(0)
		return b.field(f.Type, s.Properties[f.Name])
	case t.Kind() == reflect.Struct && !s.Type.Is("string"):
		props := s.Properties
		*s = *openapi3.NewObjectSchema()
		b.fields(t, props, s)
		slices.Sort(s.Required)
	}
	return ref
}

func customizeSchema(_ string, t reflect.Type, _ reflect.StructTag, s *openapi3.Schema) error {
	// Preserve the public JSON types across Go integer widths and OpenAPI versions.
	s.Nullable = false
	if s.Type.Is("integer") || s.Type.Is("number") {
		s.Format, s.Min, s.Max = "", nil, nil
	}
	if t == reflect.TypeFor[web.Upload]() {
		*s = *openapi3.NewStringSchema().WithFormat("binary")
	}
	return nil
}

func sometimes(t reflect.Type) bool {
	return t.PkgPath() == "go.laravel.com/validation" && strings.HasPrefix(t.Name(), "Sometimes[")
}

func (b schemaBuilder) fields(t reflect.Type, props openapi3.Schemas, s *openapi3.Schema) {
	for f := range t.Fields() {
		field := jsonField(f)
		if field.skip {
			continue
		}
		// Anonymous structs are already flattened by openapi3gen.
		if field.inline && f.Anonymous && dereference(f.Type).Kind() == reflect.Struct {
			start := len(s.Required)
			b.fields(dereference(f.Type), props, s)
			if f.Type.Kind() == reflect.Pointer {
				s.Required = s.Required[:start]
			}
			continue
		}
		item := props[field.name]
		if item == nil {
			continue
		}
		item = b.field(f.Type, item)
		field.optional = field.optional || sometimes(f.Type)
		if b.request {
			for option := range strings.SplitSeq(f.Tag.Get("request"), ",") {
				switch option {
				case "optional":
					field.optional = true
				case "nullable":
					item = nullable(item)
				}
			}
		}
		addField(s, field, item)
	}
}

func nullSchema() *openapi3.SchemaRef {
	return openapi3.NewSchema().WithTypes("null").NewRef()
}

func arraySchema(item *openapi3.SchemaRef) *openapi3.SchemaRef {
	s := openapi3.NewArraySchema()
	s.Items = item
	return s.NewRef()
}

func nullable(value *openapi3.SchemaRef) *openapi3.SchemaRef {
	// Missing multipart files are omitted, not sent as JSON null.
	if value.Value != nil && value.Value.Format == "binary" {
		return value
	}
	return (&openapi3.Schema{AnyOf: openapi3.SchemaRefs{value, nullSchema()}}).NewRef()
}

func emptySchema(ref *openapi3.SchemaRef) bool {
	return ref == nil || ref.Ref == "" && (ref.Value == nil || ref.Value.Type == nil && len(ref.Value.AnyOf) == 0)
}

func hasBinary(ref *openapi3.SchemaRef) bool {
	if ref == nil || ref.Value == nil {
		return false
	}
	s := ref.Value
	if s.Format == "binary" || hasBinary(s.Items) {
		return true
	}
	for _, field := range s.Properties {
		if hasBinary(field) {
			return true
		}
	}
	return slices.ContainsFunc(s.AnyOf, hasBinary)
}

type fieldInfo struct {
	name, description                string
	skip, inline, optional, asString bool
}

func jsonField(f reflect.StructField) fieldInfo {
	name, options, _ := strings.Cut(f.Tag.Get("json"), ",")
	inline := name == "" && (f.Anonymous || strings.Contains(options, "inline") || strings.Contains(options, "embed"))
	name = cmp.Or(name, f.Name)
	return fieldInfo{
		name:        name,
		description: f.Tag.Get("description"),
		skip:        name == "-" || name == "deleted_at" || (!inline && !f.IsExported()),
		inline:      inline,
		optional:    strings.Contains(options, "omitempty") || strings.Contains(options, "omitzero"),
		asString:    strings.Contains(options, "string"),
	}
}

func addField(s *openapi3.Schema, field fieldInfo, item *openapi3.SchemaRef) {
	if field.inline && item.Value != nil {
		embedded := item.Value
		pointer := len(embedded.AnyOf) > 0
		if pointer {
			embedded = embedded.AnyOf[0].Value
		}
		if embedded != nil && embedded.Properties != nil {
			maps.Copy(s.Properties, embedded.Properties)
			if !pointer {
				s.Required = append(s.Required, embedded.Required...)
			}
			return
		}
		if !token.IsExported(field.name) {
			return
		}
	}
	if field.asString {
		item = openapi3.NewStringSchema().NewRef()
	}
	if field.description != "" {
		// Keep field descriptions local even when two properties share a schema.
		if item.Ref != "" {
			item = &openapi3.SchemaRef{Ref: item.Ref, Extensions: map[string]any{"description": field.description}}
		} else {
			schema := *item.Value
			schema.Description = field.description
			item = schema.NewRef()
		}
	}
	s.Properties[field.name] = item
	if !field.optional {
		s.Required = append(s.Required, field.name)
	}
}

func envelope(code any, data *openapi3.SchemaRef) *openapi3.Schema {
	status := openapi3.NewIntegerSchema()
	status.Const = code
	return openapi3.NewObjectSchema().
		WithProperty("code", status).
		WithProperty("msg", openapi3.NewStringSchema()).
		WithPropertyRef("data", data).
		WithRequired([]string{"code", "msg", "data"})
}

func (op Operation) success() *openapi3.SchemaRef {
	if op.ResponseMedia != "" {
		return op.Response
	}
	data := op.Response
	if op.Page {
		data = arraySchema(data)
	}
	result := envelope(200, data)
	if op.Page {
		for _, key := range []string{"current", "size", "total"} {
			result.WithProperty(key, openapi3.NewIntegerSchema())
			result.Required = append(result.Required, key)
		}
	}
	return result.NewRef()
}
