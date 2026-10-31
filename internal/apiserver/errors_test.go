package apiserver_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	apiv1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/api/v1"
)

func pluginStatusError(t *testing.T) error {
	t.Helper()
	st, err := status.New(codes.Unavailable, "plugin kubernetes unavailable").WithDetails(&apiv1.ErrorDetail{Reason: "PLUGIN_UNAVAILABLE", Domain: "idekube"})
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Errorf("start instance: %w", st.Err())
}

// Only Connect and gRPC status errors were written for the client; every other error is logged with its full chain,
// so a mapped code such as NOT_FOUND never hides a server-side cause.
func TestErrorMapping(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		code    connect.Code
		reason  string
		message string
		logged  bool
	}{
		{name: "connect error keeps code and reason", err: fmt.Errorf("wrapped: %w", apiserver.NewError(connect.CodeFailedPrecondition, "WORKSPACE_NOT_STOPPED", "stop it first", nil)), code: connect.CodeFailedPrecondition, reason: "WORKSPACE_NOT_STOPPED", message: "stop it first"},
		{name: "plugin status keeps code and reason", err: pluginStatusError(t), code: connect.CodeUnavailable, reason: "PLUGIN_UNAVAILABLE", message: "plugin kubernetes unavailable"},
		{name: "not found", err: fmt.Errorf("load workspace: %w", db.ErrNotFound), code: connect.CodeNotFound, reason: apiserver.ReasonNotFound, logged: true},
		{name: "optimistic lock conflict", err: fmt.Errorf("update workspace: %w", db.ErrConflict), code: connect.CodeAborted, reason: apiserver.ReasonAborted, logged: true},
		{name: "deadlock", err: fmt.Errorf("decommission: %w", &pgconn.PgError{Code: "40P01"}), code: connect.CodeAborted, reason: apiserver.ReasonAborted, logged: true},
		{name: "statement timeout", err: fmt.Errorf("query: %w", &pgconn.PgError{Code: "57014"}), code: connect.CodeUnavailable, reason: apiserver.ReasonUnavailable, logged: true},
		{name: "lock timeout", err: &pgconn.PgError{Code: "55P03"}, code: connect.CodeUnavailable, reason: apiserver.ReasonUnavailable, logged: true},
		{name: "idle in transaction timeout", err: &pgconn.PgError{Code: "25P03"}, code: connect.CodeUnavailable, reason: apiserver.ReasonUnavailable, logged: true},
		{name: "commit outcome unknown", err: fmt.Errorf("db: commit: %w: %w", db.ErrCommitOutcomeUnknown, context.DeadlineExceeded), code: connect.CodeUnavailable, reason: apiserver.ReasonUnavailable, logged: true},
		{name: "canceled", err: fmt.Errorf("query: %w", context.Canceled), code: connect.CodeCanceled, reason: apiserver.ReasonCanceled, logged: true},
		{name: "deadline", err: context.DeadlineExceeded, code: connect.CodeDeadlineExceeded, reason: apiserver.ReasonDeadlineExceeded, logged: true},
		{name: "other database error", err: &pgconn.PgError{Code: "23505", Message: "duplicate key value violates unique constraint \"users_email\""}, code: connect.CodeInternal, reason: apiserver.ReasonInternal, message: "internal error", logged: true},
		{name: "unknown error", err: errors.New("dial tcp 10.0.0.7:5432: refused"), code: connect.CodeInternal, reason: apiserver.ReasonInternal, message: "internal error", logged: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs syncBuffer
			ctx := observability.WithRequestID(t.Context(), "req-1")
			ctx = observability.WithLogger(ctx, observability.NewLogger(&logs, slog.LevelDebug, "test"))
			mapped := apiserver.ToConnectError(ctx, tt.err)
			requireCode(t, mapped, tt.code, tt.reason)
			var connectErr *connect.Error
			if !errors.As(mapped, &connectErr) {
				t.Fatalf("%T is not a *connect.Error", mapped)
			}
			if tt.message != "" && connectErr.Message() != tt.message {
				t.Errorf("message = %q, want %q", connectErr.Message(), tt.message)
			}
			var logged bool
			for _, record := range logRecords(t, logs.String()) {
				if record[observability.FieldRequestID] == "req-1" && record[observability.FieldError] == tt.err.Error() {
					logged = true
				}
			}
			if logged != tt.logged {
				t.Errorf("full error logged under the request ID = %v, want %v:\n%s", logged, tt.logged, logs.String())
			}
		})
	}
	if apiserver.ToConnectError(t.Context(), nil) != nil {
		t.Error("nil error mapped to an error")
	}
}
