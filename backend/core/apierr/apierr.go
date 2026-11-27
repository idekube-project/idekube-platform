// Package apierr defines the errors an API handler returns on purpose. Their
// body is always {"code", "message"}; clients branch on the code.
package apierr

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrorBody is the JSON shape of every error response.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Every problem found in the request, for a form to show by its field.
	Details []ErrorDetail `json:"details,omitempty" required:"false"`
}

// ErrorDetail is one thing wrong with a request, at a location such as
// body.resources.cpu.
type ErrorDetail struct {
	Location string `json:"location"`
	Message  string `json:"message"`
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

type permanent struct{ error }

func (p permanent) Unwrap() error   { return p.error }
func (p permanent) Permanent() bool { return true }

// lasting is an error that says whether trying again could get past it,
// e.g. a recovered panic.
type lasting interface{ Permanent() bool }

// Permanent marks an error that trying again will not fix.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanent{err}
}

// Public is an error whose code and message may be shown, e.g. a worker's
// answer, and which trying again may get past.
type Public interface {
	error
	Public() (code, message string)
}

// Failure is what an error means: what is shown of it, whether trying
// again may succeed, and whether it is the server's fault, to be logged
// with its cause.
type Failure struct {
	*Error
	Permanent bool
	Fault     bool
}

// Errors classifies errors for the API, jobs and reconcilers alike.
// Modules declare the constraints whose violation a client causes; the
// violation of any other is the server's fault.
type Errors struct {
	constraints map[string]*Error
}

func NewErrors() *Errors {
	return &Errors{constraints: map[string]*Error{}}
}

// Declare adds constraints by name; called at assembly only.
func (e *Errors) Declare(constraints map[string]*Error) error {
	for name, err := range constraints {
		if _, ok := e.constraints[name]; ok {
			return fmt.Errorf("constraint %s is declared twice", name)
		}
		e.constraints[name] = err
	}
	return nil
}

// Constraints lists the declared constraints, e.g. to check that they exist.
func (e *Errors) Constraints() []string {
	return slices.Sorted(maps.Keys(e.constraints))
}

// Classify tells what err means.
func (e *Errors) Classify(err error) Failure {
	var said lasting
	marked := errors.As(err, &said) && said.Permanent()
	if apiErr, ok := errors.AsType[*Error](err); ok {
		retry := apiErr.Status >= http.StatusInternalServerError || apiErr.Status == http.StatusRequestTimeout ||
			apiErr.Status == http.StatusTooEarly || apiErr.Status == http.StatusTooManyRequests
		return Failure{Error: apiErr, Permanent: marked || !retry, Fault: apiErr.Status >= http.StatusInternalServerError}
	}
	if public, ok := errors.AsType[Public](err); ok {
		code, message := public.Public()
		return Failure{Error: New(http.StatusBadGateway, code, "%s", message), Permanent: marked}
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		if declared, ok := e.constraints[pgErr.ConstraintName]; ok && pgErr.ConstraintName != "" {
			return Failure{Error: declared, Permanent: true}
		}
		switch class := pgErr.Code[:2]; {
		case class == "40", class == "08", class == "53", strings.HasPrefix(pgErr.Code, "57P0"):
			// Serialization, connections, resources, shutdown: they pass.
			return Failure{Error: New(http.StatusServiceUnavailable, "unavailable", "the service is temporarily busy; try again"), Permanent: marked}
		case class == "22", class == "23":
			// Input is validated before it reaches the database, and the
			// constraints clients can break are declared: this is a bug.
			return Failure{Error: Internal(), Permanent: true, Fault: true}
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return Failure{Error: New(http.StatusGatewayTimeout, "timeout", "the operation took too long"), Permanent: marked, Fault: true}
	}
	return Failure{Error: Internal(), Permanent: marked, Fault: true}
}

// CodeFor names a status the server answers on its own, e.g. 405.
func CodeFor(status int) string {
	return strings.ReplaceAll(strings.ToLower(http.StatusText(status)), " ", "_")
}
