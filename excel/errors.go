package excel

import (
	"archive/zip"
	"compress/flate"
	"encoding/xml"
	"errors"

	"github.com/xuri/excelize/v2"
)

// IsFormatError recognizes workbook parser errors without unwrapping application errors.
func IsFormatError(err error) bool {
	switch err {
	case zip.ErrFormat, zip.ErrChecksum, zip.ErrAlgorithm,
		excelize.ErrWorkbookFileFormat, excelize.ErrWorkbookPassword, excelize.ErrSheetNameBlank:
		return true
	}
	switch err.(type) {
	case *xml.SyntaxError, flate.CorruptInputError, excelize.ErrSheetNotExist:
		return true
	}
	return false
}

type HeaderErrorKind string

const (
	MissingHeaderRow HeaderErrorKind = "missing_header_row"
	MissingHeader    HeaderErrorKind = "missing_header"
	DuplicateHeader  HeaderErrorKind = "duplicate_header"
)

// HeaderError identifies a problem in the uploaded worksheet's header row.
type HeaderError struct {
	Kind   HeaderErrorKind `json:"kind"`
	Column string          `json:"column,omitempty"`
}

func (e *HeaderError) Error() string {
	switch e.Kind {
	case MissingHeaderRow:
		return "缺少表头，请使用导入模板"
	case MissingHeader:
		return "缺少「" + e.Column + "」列"
	case DuplicateHeader:
		return "「" + e.Column + "」列重复"
	}
	return "表头格式有误，请使用导入模板"
}

type rejection string

func (r rejection) Error() string { return string(r) }

// Reject tells Import to record a row failure and continue with the next row.
// The message is visible to anyone who receives the correction workbook.
func Reject(message string) error {
	return rejection(message)
}

// Follow single-error wrappers only. A joined error may include a failed rollback.
func rowRejection(err error) (rejection, bool) {
	for ; err != nil; err = errors.Unwrap(err) {
		if reason, ok := err.(rejection); ok {
			return reason, true
		}
	}
	return "", false
}
