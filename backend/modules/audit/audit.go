// Package audit records who changed what, in the same transaction as the change.
package audit

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/audit/store"
)

type Settings struct {
	RetentionDays int `json:"retention_days" doc:"Audit records older than this are deleted."`
}

var Section = settings.New("audit", "Audit", func() Settings { return Settings{RetentionDays: 180} })

// Detail is free-form context of a record, e.g. the fields that changed.
type Detail = map[string]any

// Record adds an audit record to the caller's transaction: it commits with
// the change or not at all. A nil actor is the system itself.
func Record(ctx context.Context, tx *db.Tx, actor *authz.Principal, action, target string, detail Detail) error {
	if detail == nil {
		detail = Detail{}
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	row := store.InsertAuditLogParams{
		ActorName: "system",
		Action:    action,
		Target:    truncate(target, 128),
		IP:        api.ClientIP(ctx),
		Detail:    raw,
	}
	if actor != nil {
		row.ActorID, row.ActorName = &actor.ID, actor.Username
	}
	return store.New(tx).InsertAuditLog(ctx, row)
}

func truncate(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

type AuditLogOut struct {
	ID        int64      `json:"id"`
	At        time.Time  `json:"at"`
	ActorID   *uuid.UUID `json:"actor_id"`
	ActorName string     `json:"actor_name"`
	Action    string     `json:"action"`
	Target    string     `json:"target"`
	IP        string     `json:"ip"`
	Detail    Detail     `json:"detail"`
}

type listInput struct {
	api.Paging
	Q      string    `query:"q"`
	Action string    `query:"action"`
	Since  time.Time `query:"since"`
	Until  time.Time `query:"until"`
}

func optional(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func list(ctx context.Context, r *api.Request, in *listInput) (*api.Body[api.Page[AuditLogOut]], error) {
	q := store.New(r.Tx)
	rows, err := q.ListAuditLogs(ctx, store.ListAuditLogsParams{
		Q: in.Q, Action: in.Action, Since: optional(in.Since), Until: optional(in.Until),
		Lim: in.Limit, Off: in.Offset,
	})
	if err != nil {
		return nil, err
	}
	total, err := q.CountAuditLogs(ctx, store.CountAuditLogsParams{
		Q: in.Q, Action: in.Action, Since: optional(in.Since), Until: optional(in.Until),
	})
	if err != nil {
		return nil, err
	}
	page := api.Page[AuditLogOut]{Items: make([]AuditLogOut, len(rows)), Total: total}
	for i, row := range rows {
		detail := Detail{}
		if err := json.Unmarshal(row.Detail, &detail); err != nil {
			return nil, err
		}
		page.Items[i] = AuditLogOut{
			ID: row.ID, At: row.At, ActorID: row.ActorID, ActorName: row.ActorName,
			Action: row.Action, Target: row.Target, IP: row.IP, Detail: detail,
		}
	}
	return api.Reply(page), nil
}

func New(d *module.Deps) *module.Module {
	return &module.Module{
		Name: "audit",
		Routes: func(a *api.API) {
			api.Register(a, api.Operation(http.MethodGet, "/v1/audit", "list_audit_logs", "audit"),
				api.Require("audit:read"), list)
		},
		Settings:    []settings.Entry{Section},
		Permissions: []authz.Permission{{Name: "audit:read", Description: "Read the audit log."}},
		Grants:      map[string][]string{"admin": {"audit:read"}, "auditor": {"audit:read"}},
		Jobs: []jobs.Kind{{Name: "audit.prune", Every: time.Hour, Run: func(ctx context.Context, job *jobs.Job) error {
			deleted, err := store.New(d.Pool).PruneAuditLogs(ctx, int32(Section.Get().RetentionDays))
			job.Result = map[string]int64{"deleted": deleted}
			return err
		}}},
	}
}
