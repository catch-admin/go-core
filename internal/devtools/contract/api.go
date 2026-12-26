package contract

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"go.laravel.com/web"

	"go.catchadmin.com/catchadmin/internal/devtools/report"
	"go.catchadmin.com/catchadmin/plugin"
)

func (sel Selection) GenerateAPI(ctx context.Context, path string, r *report.Report) {
	if path == "" {
		path = "docs/api/" + cmp.Or(sel.Plugin, "openapi") + ".json"
	}
	if content := sel.buildAPI(ctx, path, r); content != nil {
		r.Generated(path, content)
	}
}

// OpenAPI builds the same document as GenerateAPI without planning any file changes.
func (sel Selection) OpenAPI() ([]byte, error) {
	var r report.Report
	content := sel.buildAPI(context.Background(), "", &r)
	for _, issue := range r.Issues {
		if issue.Level == "error" {
			return nil, fmt.Errorf("catchadmin: OpenAPI %s: %s", issue.Code, issue.Message)
		}
	}
	return content, nil
}

func (sel Selection) buildAPI(ctx context.Context, path string, r *report.Report) []byte {
	doc := apiDocument()
	counts := map[string]coverage{}
	for _, contract := range sel.Build(r) {
		maps.Copy(doc.Components.Schemas, contract.definitions)
		counts[contract.Entry.Manifest.ID] = contract.coverage
		for _, route := range contract.Routes {
			uri := placeholder.ReplaceAllString(route.URI, "{$1}")
			for i, method := range route.Methods {
				if method == "HEAD" && slices.Contains(route.Methods, "GET") {
					continue
				}
				if item := doc.Paths.Value(uri); item != nil && item.GetOperation(method) != nil {
					r.Fail("duplicate_path", path, method+" "+uri+" is registered more than once")
					continue
				}
				op := apiOperation(sel.Catalog, contract.Entry, route, contract.Operations[route.Name])
				if i > 0 {
					op.OperationID += "." + strings.ToLower(method)
				}
				doc.AddOperation(uri, method, op)
			}
		}
	}
	r.Data = counts
	if r.Failed() {
		return nil
	}
	if err := openapi3.NewLoader().ResolveRefsIn(doc, nil); err != nil {
		r.Fail("invalid_openapi", path, err.Error())
		return nil
	}
	// OpenAPI 3.1 permits a field description beside a recursive $ref.
	if err := doc.Validate(ctx, openapi3.AllowExtraSiblingFields("description")); err != nil {
		r.Fail("invalid_openapi", path, err.Error())
		return nil
	}
	content, err := report.PrettyJSON(doc)
	if err != nil {
		r.Fail("encode_failed", path, err.Error())
		return nil
	}
	return append(content, '\n')
}

func apiDocument() *openapi3.T {
	messages := openapi3.NewArraySchema().WithItems(openapi3.NewStringSchema())
	fields := openapi3.NewObjectSchema().WithAdditionalProperties(messages)
	failure := envelope(nil, openapi3.NewSchema().NewRef())
	validation := envelope(422, nullable(fields.NewRef()))
	language := openapi3.NewHeaderParameter("Accept-Language").WithSchema(openapi3.NewStringSchema()).
		WithDescription("用 zh-CN（简体中文）或 en（英文）切换支持翻译的错误提示（msg）和 422 字段提示（data）。\n\n" +
			"Use zh-CN (Simplified Chinese) or en (English) for localized error messages (msg) and 422 field errors (data).")
	language.Examples = openapi3.Examples{
		"zh-CN": {Value: openapi3.NewExample("zh-CN")},
		"en":    {Value: openapi3.NewExample("en")},
	}
	return &openapi3.T{
		OpenAPI:    "3.1.0",
		Extensions: map[string]any{"x-catchadmin-generated": true},
		Info:       &openapi3.Info{Title: "CatchAdmin", Version: plugin.ContractVersion},
		Paths:      openapi3.NewPaths(),
		Components: &openapi3.Components{
			Schemas: make(openapi3.Schemas),
			Parameters: openapi3.ParametersMap{
				"AcceptLanguage": {Value: language},
			},
			SecuritySchemes: openapi3.SecuritySchemes{
				"bearerAuth": {Value: &openapi3.SecurityScheme{Type: "http", Scheme: "bearer"}},
			},
			Responses: openapi3.ResponseBodies{
				"Error":      {Value: openapi3.NewResponse().WithDescription("CatchAdmin error").WithJSONSchema(failure)},
				"Validation": {Value: openapi3.NewResponse().WithDescription("Invalid input").WithJSONSchema(validation)},
			},
		},
	}
}

var placeholder = regexp.MustCompile(`\{([a-zA-Z0-9_]+)(?:[^}]*)\}`)

func apiOperation(catalog *plugin.Catalog, entry plugin.Entry, route web.Route, variants []Operation) *openapi3.Operation {
	errorRef := &openapi3.ResponseRef{Ref: "#/components/responses/Error"}
	op := &openapi3.Operation{
		OperationID: route.Name,
		Tags:        []string{entry.Manifest.ID},
		Extensions:  map[string]any{"x-catchadmin-handler": route.Handler},
		Responses:   openapi3.NewResponses(),
	}
	op.Responses.Set("default", errorRef)
	if Authenticated(catalog, route) {
		op.Security = &openapi3.SecurityRequirements{{"bearerAuth": {}}}
		op.Responses.Set("401", errorRef)
	}
	if permission := PermissionFor(catalog, entry, route); permission != "" {
		op.Extensions["x-catchadmin-permission"] = permission
		op.Responses.Set("403", errorRef)
	}
	for _, match := range placeholder.FindAllStringSubmatch(route.URI, -1) {
		param := openapi3.NewStringSchema()
		var values []any
		for _, v := range variants {
			if value, ok := strings.CutPrefix(v.When, match[1]+"="); ok {
				values = append(values, value)
			}
		}
		if len(values) == len(variants) {
			param.Enum = values
		}
		op.AddParameter(openapi3.NewPathParameter(match[1]).WithSchema(param))
	}
	query := openapi3.Schemas{}
	bodies, successes := mediaSchemas{}, mediaSchemas{}
	required := true
	for _, v := range variants {
		op.Description = cmp.Or(op.Description, v.Description)
		if v.Query != nil {
			maps.Copy(query, v.Query.Properties)
		}
		if v.Body != nil {
			bodies.add(v.RequestMedia, v.Body, v.When)
		}
		required = required && v.Body != nil && v.Body.Value != nil && len(v.Body.Value.Required) > 0
		successes.add(v.ResponseMedia, v.success(), v.When)
	}
	for _, key := range slices.Sorted(maps.Keys(query)) {
		param := openapi3.NewQueryParameter(key)
		param.Schema = query[key]
		op.AddParameter(param)
	}
	op.Parameters = append(op.Parameters, &openapi3.ParameterRef{Ref: "#/components/parameters/AcceptLanguage"})
	if len(bodies) > 0 {
		body := openapi3.NewRequestBody().WithDescription("Request").WithRequired(required).WithContent(bodies.content())
		op.RequestBody = &openapi3.RequestBodyRef{Value: body}
	}
	if len(successes) > 0 {
		successes.add("", envelope(400, nullSchema()).NewRef(), "")
		op.AddResponse(200, openapi3.NewResponse().WithDescription("Success or business error").WithContent(successes.content()))
	} else {
		op.AddResponse(200, openapi3.NewResponse().WithDescription("Response type not declared"))
	}
	if len(variants) > 0 {
		op.Summary = cmp.Or(variants[0].Summary, route.Name)
		op.Responses.Set("422", &openapi3.ResponseRef{Ref: "#/components/responses/Validation"})
	}
	return op
}

type mediaSchemas map[string]openapi3.SchemaRefs

func (m mediaSchemas) add(media string, shape *openapi3.SchemaRef, when string) {
	if when != "" {
		shape.Value.Extensions = map[string]any{"x-catchadmin-when": when}
	}
	media = cmp.Or(media, "application/json")
	m[media] = append(m[media], shape)
}

func (m mediaSchemas) content() openapi3.Content {
	content := openapi3.Content{}
	for media, variants := range m {
		body := variants[0]
		if len(variants) > 1 {
			body = (&openapi3.Schema{AnyOf: variants}).NewRef()
		}
		content[media] = &openapi3.MediaType{Schema: body}
	}
	return content
}
