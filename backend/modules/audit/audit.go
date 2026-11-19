// Package audit records who changed what, in the same transaction as the change.
package audit

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/audit/store"
)

type Settings struct {
	RetentionDays int `json:"retention_days" minimum:"1" doc:"Audit records older than this are deleted; export them first to keep them longer."`
}

var Section = settings.New("audit", "Audit", func() Settings { return Settings{RetentionDays: 180} })

// Detail is free-form context of a record, e.g. the fields that changed.
type Detail = map[string]any

// published is where records go on as events: the dispatcher of the
// assembled server, set when its audit module is built.
var published *events.Dispatcher

// Record adds an audit record to the caller's transaction: it commits with
// the change or not at all. It is also published as an event of type action.
// A nil actor is the system itself.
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
	recorded, err := store.New(tx).InsertAuditLog(ctx, row)
	if err != nil || published == nil {
		return err
	}
	return published.Publish(ctx, tx, events.Event{
		ID: "audit:" + strconv.FormatInt(recorded.ID, 10), Type: action, At: recorded.At,
		Actor: row.ActorID, Target: target, Detail: detail,
	})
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
		if page.Items[i], err = out(row); err != nil {
			return nil, err
		}
	}
	return api.Reply(page), nil
}

const (
	pruneBatch  = 5000
	exportBatch = 1000
)

func out(row store.AuditLog) (AuditLogOut, error) {
	detail := Detail{}
	err := json.Unmarshal(row.Detail, &detail)
	return AuditLogOut{
		ID: row.ID, At: row.At, ActorID: row.ActorID, ActorName: row.ActorName,
		Action: row.Action, Target: row.Target, IP: row.IP, Detail: detail,
	}, err
}

// export streams the records a filter selects as JSON Lines, oldest first,
// page by page, so that a year of records is kept before retention removes it.
func export(pool *pgxpool.Pool) func(context.Context, *api.Request, *listInput) (*huma.StreamResponse, error) {
	return func(ctx context.Context, r *api.Request, in *listInput) (*huma.StreamResponse, error) {
		filter := store.ExportAuditLogsParams{
			Q: in.Q, Action: in.Action, Since: optional(in.Since), Until: optional(in.Until), Lim: exportBatch,
		}
		if err := Record(ctx, r.Tx, r.Actor, "audit.export", "", Detail{
			"q": in.Q, "action": in.Action, "since": filter.Since, "until": filter.Until,
		}); err != nil {
			return nil, err
		}
		return &huma.StreamResponse{Body: func(hctx huma.Context) {
			hctx.SetHeader("Content-Type", "application/x-ndjson")
			hctx.SetHeader("Content-Disposition", `attachment; filename="audit.jsonl"`)
			writer := hctx.BodyWriter()
			encoder := json.NewEncoder(writer)
			for {
				rows, err := store.New(pool).ExportAuditLogs(hctx.Context(), filter)
				for i := 0; err == nil && i < len(rows); i++ {
					var record AuditLogOut
					if record, err = out(rows[i]); err == nil {
						err = encoder.Encode(record)
					}
				}
				if err != nil {
					// The status is sent: cut the stream so the client sees it incomplete.
					slog.ErrorContext(hctx.Context(), "audit export failed", "logger", "audit", "error", err)
					panic(http.ErrAbortHandler)
				}
				if flusher, ok := writer.(http.Flusher); ok {
					flusher.Flush()
				}
				if len(rows) < exportBatch {
					return
				}
				filter.After = rows[len(rows)-1].ID
			}
		}}, nil
	}
}

// prune deletes the records retention no longer keeps.
func prune(d *module.Deps) func(context.Context, *jobs.Job) error {
	return func(ctx context.Context, job *jobs.Job) error {
		total := int64(0)
		for {
			deleted, err := store.New(d.Pool).PruneAuditLogs(ctx, store.PruneAuditLogsParams{
				RetentionDays: int32(Section.Of(d.Settings).RetentionDays), Batch: pruneBatch,
			})
			total += deleted
			job.Result = map[string]int64{"deleted": total}
			if err != nil || deleted < pruneBatch {
				return err
			}
		}
	}
}

func New(d *module.Deps) *module.Module {
	published = d.Events
	return &module.Module{
		Name: "audit",
		Routes: func(a *api.API) {
			api.Register(a, api.Operation(http.MethodGet, "/v1/audit", "list_audit_logs", "audit"),
				api.Require("audit:read"), list)
			exported := api.Operation(http.MethodGet, "/v1/audit/export", "export_audit_logs", "audit")
			exported.Description = "The records the filters select, oldest first, as JSON Lines."
			api.Register(a, exported, api.Require("audit:read"), export(d.Pool))
		},
		Settings:    []settings.Entry{Section},
		Permissions: []authz.Permission{{Name: "audit:read", Description: "Read the audit log."}},
		Grants:      map[string][]string{"admin": {"audit:read"}, "auditor": {"audit:read"}},
		Jobs:        []jobs.Kind{{Name: "audit.prune", Every: time.Hour, Run: prune(d)}},
	}
}
