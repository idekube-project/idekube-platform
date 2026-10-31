package apiserver

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	apiv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/api/v1"
)

const errorDomain = "idekube"

// Reasons of errors that carry no domain-specific reason are the names of their codes.
const (
	ReasonUnauthenticated              = "UNAUTHENTICATED"
	ReasonPermissionDenied             = "PERMISSION_DENIED"
	ReasonNotFound                     = "NOT_FOUND"
	ReasonAborted                      = "ABORTED"
	ReasonUnavailable                  = "UNAVAILABLE"
	ReasonCanceled                     = "CANCELED"
	ReasonDeadlineExceeded             = "DEADLINE_EXCEEDED"
	ReasonInvalidArgument              = "INVALID_ARGUMENT"
	ReasonInternal                     = "INTERNAL"
	ReasonUnimplemented                = "UNIMPLEMENTED"
	ReasonIdempotencyKeyReused         = "IDEMPOTENCY_KEY_REUSED"
	ReasonIdempotencyResponseNotStored = "IDEMPOTENCY_RESPONSE_NOT_STORED"
	ReasonShardMismatch                = "SHARD_MISMATCH"
	ReasonUserSuspended                = "IAM_USER_SUSPENDED"
	ReasonUserDeactivated              = "IAM_USER_DEACTIVATED"
	ReasonScopeInsufficient            = "IAM_SCOPE_INSUFFICIENT"
)

const (
	sqlStateSerializationFailure = "40001"
	sqlStateDeadlockDetected     = "40P01"
)

// NewError returns a Connect error carrying an ErrorDetail with reason in the idekube domain.
func NewError(code connect.Code, reason, message string, metadata map[string]string) *connect.Error {
	connectErr := connect.NewError(code, message)
	detail, err := connectproto.NewErrorDetail(&apiv1.ErrorDetail{Reason: reason, Domain: errorDomain, Metadata: metadata})
	if err != nil {
		return connect.NewError(connect.CodeInternal, "internal error").WithCause(fmt.Errorf("apiserver: encode error detail %s: %w", reason, err))
	}
	return connectErr.WithDetail(detail)
}

// ToConnectError maps a handler or middleware error to the error the client sees. Connect errors keep their code and
// details; gRPC status errors, such as plugin call errors, keep their code, message, and details; database errors map
// to NOT_FOUND, ABORTED, or the retryable UNAVAILABLE; anything else becomes INTERNAL with a generic message. Only
// Connect and gRPC status errors were meant for the client: every other error is logged with its full chain under the
// request ID, so a mapped code never hides a server-side cause.
func ToConnectError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	mapped, class := classify(err)
	switch class {
	case errorInternal:
		observability.Logger(ctx).Error("internal error", observability.FieldError, err)
	case errorMapped:
		observability.Logger(ctx).Warn("server error mapped to a client error", "code", mapped.Code().String(), observability.FieldError, err)
	case errorContextEnded:
		observability.Logger(ctx).Info("request ended by its context", "code", mapped.Code().String(), observability.FieldError, err)
	case errorClientFacing:
	}
	return mapped
}

type errorClass int

const (
	errorClientFacing errorClass = iota
	// errorContextEnded is a cancellation or deadline, the normal end of a stream whose client went away.
	errorContextEnded
	errorMapped
	errorInternal
)

// classify maps err without logging.
func classify(err error) (*connect.Error, errorClass) {
	var connectErr *connect.Error
	if errors.As(err, &connectErr) {
		return connectErr, errorClientFacing
	}
	if mapped, ok := fromGRPCStatus(err); ok {
		return mapped, errorClientFacing
	}
	switch {
	case errors.Is(err, db.ErrCommitOutcomeUnknown):
		return NewError(connect.CodeUnavailable, ReasonUnavailable, "the outcome of the request is unknown; retry it with the same Idempotency-Key", nil), errorMapped
	case errors.Is(err, context.Canceled):
		return NewError(connect.CodeCanceled, ReasonCanceled, "request canceled", nil), errorContextEnded
	case errors.Is(err, context.DeadlineExceeded):
		return NewError(connect.CodeDeadlineExceeded, ReasonDeadlineExceeded, "deadline exceeded", nil), errorContextEnded
	}
	if _, ok := db.ClassifySessionTimeout(err); ok {
		return NewError(connect.CodeUnavailable, ReasonUnavailable, "database busy, retry later", nil), errorMapped
	}
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, db.ErrNotFound):
		return NewError(connect.CodeNotFound, ReasonNotFound, "not found", nil), errorMapped
	case errors.Is(err, db.ErrConflict):
		return NewError(connect.CodeAborted, ReasonAborted, "concurrent change, retry", nil), errorMapped
	case errors.As(err, &pgErr) && (pgErr.Code == sqlStateDeadlockDetected || pgErr.Code == sqlStateSerializationFailure):
		return NewError(connect.CodeAborted, ReasonAborted, "concurrent change, retry", nil), errorMapped
	}
	return NewError(connect.CodeInternal, ReasonInternal, "internal error", nil), errorInternal
}

func fromGRPCStatus(err error) (*connect.Error, bool) {
	var withStatus interface{ GRPCStatus() *status.Status }
	if !errors.As(err, &withStatus) {
		return nil, false
	}
	st := withStatus.GRPCStatus()
	if st == nil {
		return nil, false
	}
	connectErr := connect.NewError(connect.Code(st.Code()), st.Message())
	for _, detail := range st.Details() {
		msg, ok := detail.(proto.Message)
		if !ok {
			continue
		}
		encoded, encodeErr := connectproto.NewErrorDetail(msg)
		if encodeErr != nil {
			return nil, false
		}
		connectErr = connectErr.WithDetail(encoded)
	}
	return connectErr, true
}

// ErrorReason returns the idekube ErrorDetail reason of a mapped error, or "" when it carries none.
func ErrorReason(err error) string {
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) {
		return ""
	}
	for _, detail := range connectErr.Details() {
		msg, decodeErr := connectproto.UnmarshalErrorDetail(detail)
		if decodeErr != nil {
			continue
		}
		if errorDetail, ok := msg.(*apiv1.ErrorDetail); ok && errorDetail.GetDomain() == errorDomain {
			return errorDetail.GetReason()
		}
	}
	return ""
}
