package resource

import (
	"net/http"
	"strconv"

	"go.catchadmin.com/catchadmin/api"
)

var (
	errRecordsRequired    = api.NewError(http.StatusUnprocessableEntity, "core.resource.records_required")
	errRecordsUnavailable = api.NewError(http.StatusNotFound, "core.resource.records_unavailable")
	errCreateOutsideScope = api.NewError(http.StatusForbidden, "core.resource.create_outside_scope")
	errUpdateOutsideScope = api.NewError(http.StatusForbidden, "core.resource.update_outside_scope")
	errAuthRequired       = api.NewError(http.StatusUnauthorized, "core.resource.auth_required")
	errNoReadableFields   = api.NewError(http.StatusForbidden, "core.resource.no_readable_fields")
	errFieldsRequired     = api.NewError(http.StatusUnprocessableEntity, "core.resource.fields_required")
	errFixedFields        = api.NewError(http.StatusUnprocessableEntity, "core.resource.fixed_fields")
	errInvalidPage        = api.NewError(http.StatusUnprocessableEntity, "core.resource.invalid_page")
	errNotFound           = api.NewError(http.StatusNotFound, "core.resource.not_found")
)

func fieldUnavailable(name string) error {
	return api.NewError(http.StatusForbidden, "core.resource.field_unavailable", "name", name, "quoted", strconv.Quote(name))
}

func sortUnavailable(name string) error {
	return api.NewError(http.StatusUnprocessableEntity, "core.resource.sort_unavailable", "name", name, "quoted", strconv.Quote(name))
}

func filterUnavailable(name string) error {
	return api.NewError(http.StatusUnprocessableEntity, "core.resource.filter_unavailable", "name", name, "quoted", strconv.Quote(name))
}

func listRequired(name string) error {
	return api.NewError(http.StatusUnprocessableEntity, "core.resource.list_required", "name", name, "quoted", strconv.Quote(name))
}

func textRequired(name string) error {
	return api.NewError(http.StatusUnprocessableEntity, "core.resource.text_required", "name", name, "quoted", strconv.Quote(name))
}
