package observability

import (
	"context"
	"errors"
	"time"

	"github.com/idekube-project/idekube-platform/internal/core/db"
)

const (
	GlobalScopeUsedAction = "audit.global_scope.used"
	globalScopeResource   = "global_scope"
)

// ScopeAuditHook implements db.ScopeAuditHook: every GlobalScope query records audit.global_scope.used, with the
// reason in details, through the Auditor in the query's transaction.
type ScopeAuditHook struct {
	auditor Auditor
}

var _ db.ScopeAuditHook = (*ScopeAuditHook)(nil)

func NewScopeAuditHook(auditor Auditor) (*ScopeAuditHook, error) {
	if auditor == nil {
		return nil, errors.New("observability: scope audit hook needs an auditor")
	}
	return &ScopeAuditHook{auditor: auditor}, nil
}

func (h *ScopeAuditHook) OnGlobalScope(ctx context.Context, tx db.Tx, reason string, actor db.Actor) error {
	return h.auditor.Record(ctx, tx, AuditEvent{
		ID:        NewAuditEventID(),
		Time:      time.Now(),
		Actor:     AuditActor{Type: actor.Type, ID: actor.ID},
		Action:    GlobalScopeUsedAction,
		Resource:  AuditResource{Type: globalScopeResource},
		Outcome:   OutcomeSuccess,
		Details:   map[string]any{"reason": reason},
		RequestID: RequestID(ctx),
		TraceID:   TraceID(ctx),
	})
}
