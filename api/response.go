// Package api provides request parameters and JSON responses for CatchAdmin routes.
package api

import (
	"net/http"

	"go.laravel.com/pagination"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

type envelope struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data any    `json:"data"`
}

func success(data any) envelope {
	return envelope{Code: http.StatusOK, Msg: "ok", Data: data}
}

func OK(data any) *web.Response {
	return web.JSON(success(data))
}

// Fail accepts a public message, validation fields or a Go error.
func Fail(reason any, status ...int) *web.Response {
	var payload envelope
	switch v := reason.(type) {
	case error:
		if len(status) > 0 {
			return web.Fail(&web.Error{Status: status[0], Err: v})
		}
		return web.Fail(v)
	case string:
		if len(status) == 0 || status[0] == http.StatusOK {
			return web.JSON(envelope{Code: http.StatusBadRequest, Msg: v})
		}
		payload.Code, payload.Msg = status[0], v
	case validation.Errors:
		payload.Code, payload.Data = http.StatusUnprocessableEntity, v
		for _, field := range v {
			if len(field.Messages) > 0 {
				payload.Msg = field.Messages[0]
				break
			}
		}
	default:
		panic("api.Fail expects a message, validation fields or an error")
	}
	return FailWithData(payload.Msg, payload.Data, payload.Code)
}

// FailWithData sends a public error message with structured details.
func FailWithData(message string, data any, status int) *web.Response {
	if message == "" {
		message = http.StatusText(status)
	}
	return web.JSON(envelope{Code: status, Msg: message, Data: data}).WithStatus(status)
}

// Page accepts the result of a Laravel Paginate call.
func Page[T any](page *pagination.Paginator[T], err error) *web.Response {
	if err != nil {
		return Fail(err)
	}
	return web.JSON(struct {
		envelope
		Current int `json:"current"`
		Size    int `json:"size"`
		Total   int `json:"total"`
	}{success(page.Items()), page.CurrentPage(), page.PerPage(), page.Total()})
}
