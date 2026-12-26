// Package contract builds the route schemas shared by inspection, verification and code generation.
package contract

import (
	"cmp"
	"maps"
	"mime"
	"reflect"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"go.catchadmin.com/catchadmin/internal/devtools/report"
	"go.catchadmin.com/catchadmin/plugin"
)

// Selection scopes a command to the host catalog or a specific plugin and route.
type Selection struct {
	Catalog               *plugin.Catalog
	Prefix, Plugin, Route string
}

func (sel Selection) Entries(r *report.Report) []plugin.Entry {
	if sel.Plugin == "" {
		return sel.Catalog.Entries()
	}
	entry, ok := sel.Catalog.Lookup(sel.Plugin)
	if !ok {
		r.Fail("unknown_plugin", "", "Plugin is not registered: "+sel.Plugin)
		return nil
	}
	return []plugin.Entry{entry}
}

type Plugin struct {
	definitions openapi3.Schemas
	Entry       plugin.Entry
	Routes      []web.Route
	Operations  map[string][]Operation
	coverage    coverage
}

type coverage struct {
	Routes   int `json:"routes"`
	Declared int `json:"declared_routes"`
}

func (sel Selection) Build(r *report.Report) []Plugin {
	var result []Plugin
	for _, entry := range sel.Entries(r) {
		routes := routesFor(entry, sel.Prefix)
		ops := declaredOperations(entry, routes, r)
		if sel.Route != "" {
			routes = slices.DeleteFunc(routes, func(route web.Route) bool { return route.Name != sel.Route })
		}
		c := Plugin{
			Entry: entry, Routes: routes, Operations: ops, definitions: make(openapi3.Schemas),
			coverage: coverage{Routes: len(routes)},
		}
		seen := map[string]bool{}
		for _, route := range routes {
			variants := ops[route.Name]
			if len(variants) == 0 {
				// Upgrade checks only report contracts that existed in the baseline.
				if r.Command != CheckUpgradeCommand {
					r.Issues = append(r.Issues, report.Issue{
						Level: "warning", Code: "unknown_operation", Path: entry.Manifest.ID,
						Route: route.Name, Reason: "missing_declaration",
						Message:    "No plugin.Operation declared for " + route.Name + ".",
						Suggestion: "Add the route and its request and response types to plugins/" + entry.Manifest.ID + "/operations.go.",
					})
				}
				continue
			}
			c.coverage.Declared++
			for i := range variants {
				op := &variants[i]
				maps.Copy(c.definitions, op.Definitions)
				op.Name = cmp.Or(op.Name, routeTypeName(route.Name))
				if !typeName.MatchString(op.Name) || seen[op.Name] {
					r.Fail("invalid_type_name", entry.Manifest.ID, "Set a unique Operation.Name for "+route.Name)
				}
				seen[op.Name] = true
			}
		}
		result = append(result, c)
	}
	return result
}

func declaredOperations(entry plugin.Entry, routes []web.Route, r *report.Report) map[string][]Operation {
	operations := make(map[string][]Operation)
	input := schemaBuilder{request: true}
	for _, op := range entry.Plugin.Operations {
		s := Operation{Definitions: make(openapi3.Schemas), Name: op.Name, Summary: op.Summary, Description: op.Description, When: op.When, Page: op.Page}
		if op.Query != nil {
			query := input.schemaFor(dereference(reflect.TypeOf(op.Query)))
			s.Query = query.Value
		}
		if op.Body != nil {
			s.Body = input.schemaFor(reflect.TypeOf(op.Body))
		}
		if op.Download != "" {
			media, _, err := mime.ParseMediaType(op.Download)
			if err != nil || !strings.Contains(media, "/") || op.Response != nil || op.Page {
				r.Fail("invalid_operation_download", entry.Manifest.ID, "Use a download media type without Response or Page for "+op.Route)
			}
			s.Response = openapi3.NewStringSchema().WithFormat("binary").NewRef()
			s.ResponseMedia = op.Download
		} else {
			s.Response = schemaBuilder{definitions: s.Definitions}.schemaFor(reflect.TypeOf(op.Response))
		}
		if op.Query != nil && (s.Query == nil || s.Query.Properties == nil) {
			r.Fail("invalid_operation_query", entry.Manifest.ID, "Use a query struct for "+op.Route)
		}
		if (s.Page && op.Response == nil) || emptySchema(s.Response) || (s.Body != nil && emptySchema(s.Body)) {
			r.Fail("invalid_operation_schema", entry.Manifest.ID, "Check the body and response types for "+op.Route)
		}
		s.prepareQuery()
		operations[op.Route] = append(operations[op.Route], s)
	}
	for name, variants := range operations {
		if !slices.ContainsFunc(routes, func(route web.Route) bool { return route.Name == name }) {
			r.Fail("unknown_operation_route", entry.Manifest.ID, "No registered route for "+name)
		}
		slices.SortFunc(variants, func(a, b Operation) int { return cmp.Compare(a.When, b.When) })
		for i := 1; i < len(variants); i++ {
			if variants[i-1].When == variants[i].When {
				r.Fail("duplicate_operation", entry.Manifest.ID, "Repeated condition on "+name)
			}
		}
	}
	return operations
}

func (op *Operation) prepareQuery() {
	if hasBinary(op.Body) {
		op.RequestMedia = "multipart/form-data"
	}
	if op.Page && op.Query == nil {
		op.Query = openapi3.NewObjectSchema()
	}
	if op.Query == nil {
		return
	}
	op.Query.Required = nil
	// A bare query key selects this variant only when the key is present.
	if _, present := op.Query.Properties[op.When]; present {
		op.Query.Required = []string{op.When}
	}
	if op.Page && op.Query.Properties != nil {
		op.Query.Properties["current"] = openapi3.NewIntegerSchema().NewRef()
		op.Query.Properties["size"] = openapi3.NewIntegerSchema().NewRef()
	}
}
func routesFor(entry plugin.Entry, prefix string) []web.Route {
	if entry.Plugin.Routes == nil {
		return nil
	}
	router := routing.New().Prefix(prefix).JSON()
	entry.Plugin.Routes(router)
	return router.Routes()
}

func AccessMiddlewareIndexes(catalog *plugin.Catalog, route web.Route) (authentication, authorization int) {
	authentication, authorization = -1, -1
	for index, name := range route.Middleware {
		contract, ok := catalog.MiddlewareContract(name)
		if !ok {
			continue
		}
		if contract.Authentication && authentication < 0 {
			authentication = index
		}
		if contract.Authorization && authorization < 0 {
			authorization = index
		}
	}
	return authentication, authorization
}

func Authenticated(catalog *plugin.Catalog, route web.Route) bool {
	authentication, _ := AccessMiddlewareIndexes(catalog, route)
	return authentication >= 0
}

func PermissionFor(catalog *plugin.Catalog, entry plugin.Entry, route web.Route) string {
	_, authorization := AccessMiddlewareIndexes(catalog, route)
	if authorization < 0 {
		return ""
	}
	return cmp.Or(entry.Plugin.PermissionActions[route.Name], route.Name)
}
