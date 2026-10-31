package apiserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/iam"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

const maxIdempotencyKeyLength = 255

// serveWrite runs a write RPC in one transaction: the Idempotency-Key record, the handler and every domain service
// that joins through NewJoiningTxRunner, and the SUCCESS audit event commit together or not at all. The response is
// sent only after the commit. A failed RPC rolls back and records its FAILURE or DENIED event in a separate
// transaction. A replay of a completed Idempotency-Key returns the stored response without running the handler and
// records no audit event: it changes nothing, and the original request was audited. When the commit outcome is
// unknown, the SUCCESS event may have committed with the write, so no FAILURE event is recorded.
func (s *Server) serveWrite(ctx context.Context, c *call, spec connect.Spec, next connect.ServerFunc, stream connect.ServerStream) error {
	success := s.auditEvent(ctx, c, observability.OutcomeSuccess, c.authorizationDetails())
	response, replayed, err := s.commitWrite(ctx, c, spec, next, stream, success)
	if errors.Is(err, db.ErrCommitOutcomeUnknown) {
		observability.Logger(ctx).Error("the commit outcome of a write RPC is unknown",
			"procedure", c.policy.procedure, "audit_event_id", success.ID, observability.FieldError, err)
		return err
	}
	if err != nil {
		s.recordOutcome(ctx, c, err)
		return err
	}
	if replayed {
		observability.Logger(ctx).Info("replayed the stored response of an Idempotency-Key", "procedure", c.policy.procedure)
	} else {
		s.committed(ctx, success)
	}
	return stream.Send(response)
}

func (s *Server) commitWrite(ctx context.Context, c *call, spec connect.Spec, next connect.ServerFunc, stream connect.ServerStream, success observability.AuditEvent) (response proto.Message, replayed bool, err error) {
	key, err := idempotencyKey(c.info)
	if err != nil {
		return nil, false, err
	}
	var hash []byte
	if key != "" {
		if hash, err = requestHash(c.request); err != nil {
			return nil, false, err
		}
	}
	err = s.deps.TxRunner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		joined := &ambientTx{tx: tx}
		ctx = context.WithValue(ctx, ambientKey{}, joined)
		if key != "" {
			rec, existing, err := s.deps.Idempotency.Begin(ctx, tx, key, c.principal.ID, c.policy.procedure, hash)
			switch {
			case errors.Is(err, db.ErrConflict):
				return NewError(connect.CodeAlreadyExists, ReasonIdempotencyKeyReused, "the Idempotency-Key was used for a different request", nil)
			case err != nil:
				return err
			case existing:
				response, err = c.policy.replay(rec)
				replayed = err == nil
				if replayed {
					// The stored response answers the same principal's identical request, which its handler scoped.
					c.subject.mark()
				}
				return err
			}
		}
		capture := &capturingStream{ServerStream: stream}
		if err := next(ctx, spec, capture); err != nil {
			return err
		}
		if err := c.subject.check(); err != nil {
			return err
		}
		if err := joined.failure(); err != nil {
			return fmt.Errorf("apiserver: a function that joined the RPC transaction failed: %w", err)
		}
		if capture.response == nil {
			return fmt.Errorf("apiserver: %s returned without a response", c.policy.procedure)
		}
		if key != "" {
			stored, err := c.policy.storedResponse(capture.response)
			if err != nil {
				return err
			}
			if err := s.deps.Idempotency.Complete(ctx, tx, key, c.principal.ID, stored); err != nil {
				return err
			}
		}
		if err := s.deps.Auditor.Record(ctx, tx, success); err != nil {
			return fmt.Errorf("apiserver: record audit event: %w", err)
		}
		response = capture.response
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return response, replayed, nil
}

func idempotencyKey(info *requestInfo) (string, error) {
	values := info.authRequest.Header.Values(HeaderIdempotencyKey)
	switch {
	case len(values) == 0:
		return "", nil
	case len(values) > 1:
		return "", NewError(connect.CodeInvalidArgument, ReasonInvalidArgument, "more than one Idempotency-Key header", nil)
	}
	key := values[0]
	// A client key never contains the separator that joins a batch RPC's key and an item ID into the item's key.
	invalid := key == "" || len(key) > maxIdempotencyKeyLength || strings.Contains(key, db.IdempotencySubKeySeparator) ||
		strings.ContainsFunc(key, func(c rune) bool { return c < '!' || c > '~' })
	if invalid {
		return "", NewError(connect.CodeInvalidArgument, ReasonInvalidArgument,
			fmt.Sprintf("Idempotency-Key must be 1 to %d visible ASCII characters other than %q", maxIdempotencyKeyLength, db.IdempotencySubKeySeparator), nil)
	}
	return key, nil
}

func (s *Server) auditEvent(ctx context.Context, c *call, outcome observability.Outcome, details map[string]any) observability.AuditEvent {
	actorType := db.ActorUser
	if c.principal.Type == iam.PrincipalService {
		actorType = db.ActorService
	}
	resourceType := c.resource.Type
	if resourceType == "" {
		resourceType = c.policy.resourceType
	}
	return observability.AuditEvent{
		ID:   newID(),
		Time: time.Now().UTC(),
		Actor: observability.AuditActor{
			Type:      actorType,
			ID:        c.principal.ID,
			IP:        c.info.clientIP,
			UserAgent: c.info.userAgent,
		},
		Action:    c.policy.action,
		Resource:  observability.AuditResource{Type: resourceType, ID: c.resource.ID, TeamID: c.resource.TeamID, Name: c.resource.Name},
		Outcome:   outcome,
		Details:   details,
		RequestID: observability.RequestID(ctx),
		TraceID:   observability.TraceID(ctx),
	}
}

// recordAlone records ev in a short transaction of its own, also after the client went away.
func (s *Server) recordAlone(ctx context.Context, ev observability.AuditEvent) error {
	ctx = context.WithoutCancel(ctx)
	err := s.deps.TxRunner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return s.deps.Auditor.Record(ctx, tx, ev)
	})
	if err != nil {
		return fmt.Errorf("apiserver: record %s audit event: %w", ev.Outcome, err)
	}
	s.committed(ctx, ev)
	return nil
}

func (s *Server) committed(ctx context.Context, ev observability.AuditEvent) {
	if s.deps.AuditCommitted != nil {
		s.deps.AuditCommitted(ctx, ev)
	}
}

type ambientKey struct{}

// ambientTx is the transaction of a write RPC, carried in its context for joining runners. It is shared by the
// handler's goroutines, so the first failure of a joined function is guarded by mu.
type ambientTx struct {
	tx  db.Tx
	mu  sync.Mutex
	err error
}

func (a *ambientTx) fail(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.err == nil {
		a.err = err
	}
}

func (a *ambientTx) failure() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.err
}

// NewJoiningTxRunner returns the TxRunner that process assembly gives domain services and repositories. Inside a
// write RPC it runs fn in the RPC's transaction, so domain writes commit atomically with the audit event; elsewhere
// it opens a new transaction of runner. A joined fn that fails rolls the whole RPC back even if its caller
// recovers from the error, as its own transaction would have rolled back. Process assembly passes the
// observability.AuditTxRunner, which refuses to open a transaction while the context carries an open one; db.BatchRunner
// gets its Independent runner instead, whose item transactions commit on their own.
func NewJoiningTxRunner(runner db.TxRunner) (db.TxRunner, error) {
	if runner == nil {
		return nil, errors.New("apiserver: joining runner needs a TxRunner")
	}
	return joiningTxRunner{runner: runner}, nil
}

type joiningTxRunner struct {
	runner db.TxRunner
}

func (r joiningTxRunner) InTx(ctx context.Context, opts db.TxOptions, fn func(ctx context.Context, tx db.Tx) error) error {
	joined, ok := ctx.Value(ambientKey{}).(*ambientTx)
	if !ok {
		return r.runner.InTx(ctx, opts, fn)
	}
	if err := fn(ctx, joined.tx); err != nil {
		joined.fail(err)
		return err
	}
	return nil
}
