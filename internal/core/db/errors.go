package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrNotFound = errors.New("db: row not found")
	ErrConflict = errors.New("db: conflicting concurrent change")
)

// SessionTimeoutKind is the label value of idekube_db_session_timeouts_total.
type SessionTimeoutKind string

const (
	SessionTimeoutIdleInTransaction SessionTimeoutKind = "idle_in_transaction"
	SessionTimeoutStatement         SessionTimeoutKind = "statement"
	SessionTimeoutLock              SessionTimeoutKind = "lock"
)

func sessionTimeoutKinds() []SessionTimeoutKind {
	return []SessionTimeoutKind{SessionTimeoutIdleInTransaction, SessionTimeoutStatement, SessionTimeoutLock}
}

const (
	sqlStateIdleInTransactionTimeout = "25P03"
	sqlStateQueryCanceled            = "57014"
	sqlStateLockNotAvailable         = "55P03"
	sqlStateUniqueViolation          = "23505"
)

// ClassifySessionTimeout reports whether err was caused by one of the session timeouts set on platform connections.
// Such failures are retryable: RPCs map them to UNAVAILABLE. Cancellation of the caller's own context is not a session timeout.
func ClassifySessionTimeout(err error) (SessionTimeoutKind, bool) {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "", false
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return "", false
	}
	switch pgErr.Code {
	case sqlStateIdleInTransactionTimeout:
		return SessionTimeoutIdleInTransaction, true
	case sqlStateQueryCanceled:
		return SessionTimeoutStatement, true
	case sqlStateLockNotAvailable:
		return SessionTimeoutLock, true
	}
	return "", false
}
