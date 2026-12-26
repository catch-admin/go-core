package exceltask

import (
	"context"
	"errors"
	"net/http"

	"go.catchadmin.com/catchadmin/api"
	"go.catchadmin.com/catchadmin/excel"
	"go.laravel.com/lang"
)

var (
	errInvalidWorkbook = api.NewError(http.StatusUnprocessableEntity, "core.excel.invalid_workbook")
	errMissingFile     = api.NewError(http.StatusUnprocessableEntity, "core.excel.missing_file")
)

func headerKey(header *excel.HeaderError) string {
	switch header.Kind {
	case excel.MissingHeaderRow, excel.MissingHeader, excel.DuplicateHeader:
		return "core.excel." + string(header.Kind)
	}
	return "core.excel.invalid_header"
}

// HeaderMessage translates a worksheet header error for a background task.
func HeaderMessage(ctx context.Context, header *excel.HeaderError) string {
	return lang.Get(ctx, headerKey(header), "column", header.Column)
}

func importFailure(err error) error {
	if header, ok := err.(*excel.HeaderError); ok {
		return api.NewError(http.StatusUnprocessableEntity, headerKey(header), "column", header.Column).WithData(header)
	}
	if excel.IsFormatError(err) {
		return errInvalidWorkbook
	}
	if errors.Is(err, http.ErrMissingFile) {
		return errMissingFile
	}
	return nil
}
