// Package apierr defines the errors an API handler returns on purpose. Their
// body is always {"code", "message"}; clients branch on the code.
package apierr

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrorBody is the JSON shape of every error response.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Error struct {
	Status int `json:"-"`
	// Seconds the client should wait before trying again, for a 429 or 503.
	RetryAfter int `json:"-"`
	ErrorBody
}

func (e *Error) Error() string  { return e.Message }
func (e *Error) GetStatus() int { return e.Status }

// GetHeaders are the headers the error is answered with.
func (e *Error) GetHeaders() http.Header {
	headers := http.Header{}
	if e.RetryAfter > 0 {
		headers.Set("Retry-After", strconv.Itoa(e.RetryAfter))
	}
	return headers
}

// Schema documents the response body as ErrorBody.
func (e *Error) Schema(r huma.Registry) *huma.Schema {
	return r.Schema(reflect.TypeFor[ErrorBody](), true, "")
}

func New(status int, code, format string, args ...any) *Error {
	message := fmt.Sprintf(format, args...)
	if message == "" {
		message = strings.ReplaceAll(code, "_", " ")
	}
	return &Error{Status: status, ErrorBody: ErrorBody{Code: code, Message: message}}
}

// BadRequest is a request the server understands but refuses as it stands.
func BadRequest(code, format string, args ...any) *Error {
	return New(http.StatusBadRequest, code, format, args...)
}

func Unauthorized(code, format string, args ...any) *Error {
	return New(http.StatusUnauthorized, code, format, args...)
}

func Forbidden(code, format string, args ...any) *Error {
	return New(http.StatusForbidden, code, format, args...)
}

func NotFound(code, format string, args ...any) *Error {
	return New(http.StatusNotFound, code, format, args...)
}

func Conflict(code, format string, args ...any) *Error {
	return New(http.StatusConflict, code, format, args...)
}

func Invalid(format string, args ...any) *Error {
	return New(http.StatusUnprocessableEntity, "invalid", format, args...)
}

func QuotaExceeded(dimension, format string, args ...any) *Error {
	return New(http.StatusUnprocessableEntity, "quota_exceeded."+dimension, format, args...)
}

// IsNotFound reports an error that answers 404.
func IsNotFound(err error) bool {
	apiErr, ok := errors.AsType[*Error](err)
	return ok && apiErr.Status == http.StatusNotFound
}

// Internal hides the cause of an unexpected failure; it belongs in the log.
func Internal() *Error {
	return New(http.StatusInternalServerError, "internal_error", "internal server error")
}

// From turns any error a handler returns into the error the client sees.
// Constraint violations are conflicts the client caused.
func From(err error) *Error {
	if apiErr, ok := errors.AsType[*Error](err); ok {
		return apiErr
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch {
		case strings.HasPrefix(pgErr.Code, "23"):
			return Conflict("conflict", "the resource already exists or is still referenced")
		case pgErr.Code == "22001":
			return Invalid("a value is too long")
		}
	}
	return Internal()
}

// CodeFor names a status the server answers on its own, e.g. 405.
func CodeFor(status int) string {
	return strings.ReplaceAll(strings.ToLower(http.StatusText(status)), " ", "_")
}
