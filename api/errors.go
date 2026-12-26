package api

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"go.laravel.com/lang"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

// Error retains the translation key until a plugin request is rendered.
type Error struct {
	status   int
	key      string
	field    string
	pairs    []any
	count    *int
	business bool
	data     any
}

// NewError defers translation until api.Fail renders the error. Supply placeholder
// names and values in pairs, as for lang.Get.
func NewError(status int, key string, pairs ...any) *Error {
	return &Error{status: status, key: key, pairs: slices.Clone(pairs)}
}

// BusinessError keeps the HTTP 200, code 400 contract of Fail(message).
func BusinessError(key string, pairs ...any) *Error {
	e := NewError(http.StatusBadRequest, key, pairs...)
	e.business = true
	return e
}

// FieldError attaches a message to a single input field in a 422 response.
func FieldError(field, key string, pairs ...any) *Error {
	e := NewError(http.StatusUnprocessableEntity, key, pairs...)
	e.field = field
	return e
}

// PageSizeLimit reports the page size allowed by a list endpoint.
func PageSizeLimit(max int) error {
	return NewError(http.StatusUnprocessableEntity, "core.validation.page_size", "max", max)
}

// WithCount selects the translated plural form and fills :count.
func (e Error) WithCount(count int) *Error {
	e.count = &count
	return &e
}

// WithData attaches public details to a NewError 4xx response. It returns a
// copy so a shared error can be reused across requests.
func (e Error) WithData(data any) *Error {
	e.data = data
	return &e
}

func (e *Error) Error() string   { return e.key }
func (e *Error) StatusCode() int { return e.status }

// RenderError formats a plugin route failure after Laravel has reported its cause.
func RenderError(r *web.Request, err error) *web.Response {
	status := web.StatusOf(err)
	res := errorResponse(r, err, status)
	if e, ok := errors.AsType[*web.Error](err); ok && len(e.Header) > 0 {
		maps.Copy(res.Header, e.Header)
		res.Header.Set("Content-Type", "application/json")
		res.Header.Del("Content-Length")
	}
	return res
}

func errorResponse(r *web.Request, err error, status int) *web.Response {
	if status >= http.StatusInternalServerError {
		return Fail(statusMessage(r, status), status)
	}
	if status == http.StatusUnprocessableEntity {
		if invalid, ok := errors.AsType[*web.InputError](err); ok {
			return Fail(invalid.Fields)
		}
	}
	// Respect the outermost HTTP error even when it wraps another public error.
	source, _ := errors.AsType[interface {
		error
		StatusCode() int
	}](err)
	if e, ok := source.(*Error); ok {
		var msg string
		if e.count != nil {
			msg = lang.Choice(r, *e.count, e.key, e.key, e.pairs...)
		} else {
			msg = lang.Get(r, e.key, e.pairs...)
		}
		if msg == e.key {
			msg = statusMessage(r, status)
		}
		if e.business {
			return Fail(msg)
		}
		if e.field != "" {
			var fields validation.Errors
			fields.Add(e.field, msg)
			return Fail(fields)
		}
		return FailWithData(msg, e.data, status)
	}
	msg := web.PublicMessage(r, err)
	if msg == http.StatusText(status) {
		msg = statusMessage(r, status)
	}
	return Fail(msg, status)
}

func statusMessage(r *web.Request, status int) string {
	key := "core.http." + strconv.Itoa(status)
	if msg := lang.Get(r, key); msg != key {
		return msg
	}
	return http.StatusText(status)
}
