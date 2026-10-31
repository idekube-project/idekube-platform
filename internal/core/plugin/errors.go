package plugin

import (
	"errors"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	apiv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/api/v1"
)

const (
	ReasonIncompatible          = "PLUGIN_INCOMPATIBLE"
	ReasonUnavailable           = "PLUGIN_UNAVAILABLE"
	ReasonTimeout               = "PLUGIN_TIMEOUT"
	ReasonCircuitOpen           = "PLUGIN_CIRCUIT_OPEN"
	ReasonConfigInvalid         = "PLUGIN_CONFIG_INVALID"
	ReasonExtensionPointUnknown = "PLUGIN_EXTENSION_POINT_UNKNOWN"
	ReasonCardinalityViolation  = "PLUGIN_CARDINALITY_VIOLATION"
	ReasonNotRegistered         = "PLUGIN_NOT_REGISTERED"
	ReasonDuplicate             = "PLUGIN_DUPLICATE"
	ReasonPointSealed           = "PLUGIN_POINT_SEALED"
)

const errorDomain = "idekube"

var (
	ErrDuplicatePlugin   = errors.New("plugin: duplicate builtin")
	ErrPointSealed       = errors.New("plugin: extension point sealed")
	ErrNotRegistered     = errors.New("plugin: builtin not registered")
	ErrConfigInvalid     = errors.New("plugin: invalid configuration")
	ErrCardinality       = errors.New("plugin: cardinality violated")
	ErrPluginNotFound    = errors.New("plugin: not enabled")
	ErrPluginUnavailable = errors.New("plugin: unavailable")
)

// Reason returns the error reason of a framework error or of a call error produced by an Invoker, or "" for any
// other error.
func Reason(err error) string {
	if err == nil {
		return ""
	}
	sentinels := []struct {
		err    error
		reason string
	}{
		{ErrDuplicatePlugin, ReasonDuplicate},
		{ErrPointSealed, ReasonPointSealed},
		{ErrNotRegistered, ReasonNotRegistered},
		{ErrConfigInvalid, ReasonConfigInvalid},
		{ErrCardinality, ReasonCardinalityViolation},
		{ErrPluginNotFound, ReasonUnavailable},
		{ErrPluginUnavailable, ReasonUnavailable},
	}
	for _, sentinel := range sentinels {
		if errors.Is(err, sentinel.err) {
			return sentinel.reason
		}
	}
	var withStatus interface{ GRPCStatus() *status.Status }
	if !errors.As(err, &withStatus) {
		return ""
	}
	for _, detail := range withStatus.GRPCStatus().Details() {
		if errorDetail, ok := detail.(*apiv1.ErrorDetail); ok && errorDetail.GetDomain() == errorDomain {
			return errorDetail.GetReason()
		}
	}
	return ""
}

// callError is a gRPC status error that keeps the error it replaced reachable through errors.Is and errors.As.
type callError struct {
	status *status.Status
	cause  error
}

func (e *callError) Error() string {
	return e.status.Err().Error()
}

func (e *callError) GRPCStatus() *status.Status {
	return e.status
}

func (e *callError) Unwrap() error {
	return e.cause
}

func newCallError(code codes.Code, reason string, cause error, format string, args ...any) error {
	message := fmt.Sprintf(format, args...)
	st, err := status.New(code, message).WithDetails(&apiv1.ErrorDetail{Reason: reason, Domain: errorDomain})
	if err != nil {
		return fmt.Errorf("plugin: attach %s detail to %q: %w", reason, message, err)
	}
	return &callError{status: st, cause: cause}
}
