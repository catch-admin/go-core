package contract

import (
	"maps"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/getkin/kin-openapi/openapi3"

	"go.catchadmin.com/catchadmin/internal/devtools/report"
)

func comparePlugin(r *report.Report, id string, old, now pluginRelease, base release) {
	from, err := semver.NewVersion(old.Version)
	if err != nil || old.Routes == nil || old.Migrations == nil {
		r.Fail("invalid_snapshot", id, "Incomplete plugin release")
		return
	}
	to, _ := semver.NewVersion(now.Version)
	if to.LessThan(from) {
		r.Fail("version_downgrade", id, old.Version+" -> "+now.Version)
	}
	if old.Core != now.Core && !compatible(base.Core, now.Core) {
		r.Fail("core_incompatible", id, "Previous core "+base.Core+" does not satisfy "+now.Core)
	}
	for dependency, constraint := range now.Requires {
		if _, ok := old.Requires[dependency]; !ok {
			r.Fail("dependency_added", id, "New dependency: "+dependency+" "+constraint)
		} else if previous, ok := base.Plugins[dependency]; ok && !compatible(previous.Version, constraint) {
			r.Fail("dependency_incompatible", id, dependency+" "+previous.Version+" does not satisfy "+constraint)
		} else if old.Requires[dependency] != constraint {
			r.Warn("dependency_changed", id, dependency+": "+old.Requires[dependency]+" -> "+constraint)
		}
	}
	for _, key := range old.Permissions {
		if !slices.Contains(now.Permissions, key) {
			r.Fail("permission_removed", id, key)
		}
	}
	for name, menu := range old.Menus {
		if now.Menus[name] != menu {
			r.Warn("menu_changed", id, name+": "+menu+" -> "+now.Menus[name])
		}
	}
	for name, hash := range old.Migrations {
		current, ok := now.Migrations[name]
		switch {
		case !ok:
			r.Fail("migration_removed", id, name)
		case hash == "" || current == "":
			r.Warn("migration_unverified", id, name+" has no comparable checksum")
		case hash != current:
			r.Fail("migration_changed", id, name)
		}
	}
	for name, route := range old.Routes {
		next, ok := now.Routes[name]
		if !ok {
			r.Fail("route_removed", id, name)
			continue
		}
		if route.URI != next.URI || route.Domain != next.Domain || !slices.Equal(route.Methods, next.Methods) {
			r.Fail("route_changed", id, name+": "+strings.Join(route.Methods, "|")+" "+route.URI+" -> "+strings.Join(next.Methods, "|")+" "+next.URI)
		}
		if route.Permission != next.Permission || !slices.Equal(route.Middleware, next.Middleware) {
			r.Fail("access_changed", id, name+" changed its permission or middleware stack")
		}
		for _, before := range route.Operations {
			i := slices.IndexFunc(next.Operations, func(s Operation) bool { return s.When == before.When })
			if i < 0 {
				r.Fail("operation_removed", id, name+" "+before.When)
				continue
			}
			after := next.Operations[i]
			if field := operationChange(before, after); field != "" {
				r.Fail("schema_changed", id, strings.TrimSpace(name+" "+before.When)+" changed "+field)
			}
		}
	}
}

func compatible(version, constraint string) bool {
	if constraint == "" {
		return true
	}
	v, err := semver.NewVersion(version)
	if err != nil {
		return false
	}
	c, err := semver.NewConstraint(constraint)
	return err == nil && c.Check(v)
}

func operationChange(old, now Operation) string {
	if field := changedSchema("query", old.Query, now.Query, true); field != "" {
		return field
	}
	if old.RequestMedia != now.RequestMedia {
		return "request media type"
	}
	if field := changedField("body", old.Body, now.Body, true); field != "" {
		return field
	}
	if old.ResponseMedia != now.ResponseMedia {
		return "response media type"
	}
	if old.Page != now.Page {
		return "pagination"
	}
	for _, name := range slices.Sorted(maps.Keys(old.Definitions)) {
		before, after := old.Definitions[name], now.Definitions[name]
		if field := changedField("response."+name, before, after, false); field != "" {
			return field
		}
	}
	return changedField("response", old.Response, now.Response, false)
}

// Old clients may omit optional inputs and still expect previously required outputs.
func changedField(path string, old, now *openapi3.SchemaRef, input bool) string {
	if old == nil && (now == nil || input && now.Value != nil && len(now.Value.Required) == 0) {
		return ""
	}
	if old == nil || now == nil || old.Ref != now.Ref {
		return path
	}
	// Referenced definitions are compared once in operationChange.
	if old.Ref != "" {
		return ""
	}
	return changedSchema(path, old.Value, now.Value, input)
}

func changedSchema(path string, old, now *openapi3.Schema, input bool) string {
	if old == nil && (now == nil || input && len(now.Required) == 0) {
		return ""
	}
	if old == nil || now == nil || !slices.Equal(old.Type.Slice(), now.Type.Slice()) || old.Format != now.Format || len(old.AnyOf) != len(now.AnyOf) {
		return path
	}
	for i := range old.AnyOf {
		if diff := changedField(path, old.AnyOf[i], now.AnyOf[i], input); diff != "" {
			return diff
		}
	}
	if diff := changedField(path+"[]", old.Items, now.Items, input); diff != "" {
		return diff
	}
	if diff := changedField(path+".*", old.AdditionalProperties.Schema, now.AdditionalProperties.Schema, input); diff != "" {
		return diff
	}
	required, provided := old.Required, now.Required
	if input {
		required, provided = provided, required
	}
	for _, name := range required {
		if !slices.Contains(provided, name) {
			return path + "." + name
		}
	}
	for _, name := range slices.Sorted(maps.Keys(old.Properties)) {
		field := old.Properties[name]
		current, ok := now.Properties[name]
		if !ok {
			return path + "." + name
		}
		if diff := changedField(path+"."+name, field, current, input); diff != "" {
			return diff
		}
	}
	return ""
}
