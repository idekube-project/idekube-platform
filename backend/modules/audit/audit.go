// Package audit serves the audit log that core/audit records, and keeps it
// to its retention.
package audit

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/audit/store"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
)

type Settings struct {
	RetentionDays int `json:"retention_days" unit:"days" minimum:"1" doc:"Audit records older than this are deleted; export them first to keep them longer."`
}

var Section = settings.New("audit", "Audit", func() Settings { return Settings{RetentionDays: 180} })

type AuditLogOut struct {
	ID        int64      `json:"id"`
	At        time.Time  `json:"at"`
	ActorID   *uuid.UUID `json:"actor_id"`
	ActorName string     `json:"actor_name"`
	// Who acted as the actor, when someone impersonated them.
	ImpersonatorID   *uuid.UUID   `json:"impersonator_id"`
	ImpersonatorName string       `json:"impersonator_name"`
	Action           audit.Action `json:"action"`
	Target           string       `json:"target"`
	IP               string       `json:"ip"`
	RequestID        string       `json:"request_id,omitempty"`
	TraceID          string       `json:"trace_id,omitempty"`
	TeamID           *uuid.UUID   `json:"team_id,omitempty"`
	ActorClientID    string       `json:"actor_client_id,omitempty"`
	EndUserSubject   string       `json:"end_user_subject,omitempty"`
	Detail           audit.Detail `json:"detail"`
}

type listInput struct {
	api.Paging
	Q       string    `query:"q"`
	Action  string    `query:"action"`
	Target  string    `query:"target" doc:"Exact target identifier filter (indexed)."`
	Subject string    `query:"subject" doc:"Exact delegated end-user subject filter (indexed)."`
	TeamID  string    `query:"team_id" doc:"Exact team UUID filter (indexed)."`
	Since   time.Time `query:"since"`
	Until   time.Time `query:"until"`
}

type teamListInput struct {
	TeamID uuid.UUID `path:"team_id"`
	api.Paging
	Q       string    `query:"q"`
	Action  string    `query:"action"`
	Target  string    `query:"target" doc:"Exact target identifier filter (indexed)."`
	Subject string    `query:"subject" doc:"Exact delegated end-user subject filter (indexed)."`
	Since   time.Time `query:"since"`
	Until   time.Time `query:"until"`
}

func optional(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func parseOptionalUUID(raw string) (*uuid.UUID, error) {
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, apierr.Invalid("team_id must be a valid UUID")
	}
	return &id, nil
}

func list(ctx context.Context, r *api.Request, in *listInput) (*api.Body[api.Page[AuditLogOut]], error) {
	teamID, err := parseOptionalUUID(in.TeamID)
	if err != nil {
		return nil, err
	}
	q := store.New(r.Tx)
	rows, err := q.ListAuditLogs(ctx, store.ListAuditLogsParams{
		TeamID: teamID, Target: in.Target, Subject: in.Subject,
		Q: in.Q, Action: in.Action, Since: optional(in.Since), Until: optional(in.Until),
		Lim: in.Limit, Off: in.Offset,
	})
	if err != nil {
		return nil, err
	}
	total, err := q.CountAuditLogs(ctx, store.CountAuditLogsParams{
		TeamID: teamID, Target: in.Target, Subject: in.Subject,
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

func listTeam(ctx context.Context, r *api.Request, in *teamListInput) (*api.Body[api.Page[AuditLogOut]], error) {
	if in.TeamID == uuid.Nil {
		return nil, apierr.NotFound("not_found", "team not found")
	}
	// Require team admin/owner membership or global audit:read; non-members receive 404.
	if err := team.Authorize(ctx, r.Tx, r.Actor, in.TeamID, nil, true, team.Override{Read: "audit:read", Manage: "audit:read"}); err != nil {
		return nil, err
	}
	q := store.New(r.Tx)
	rows, err := q.ListTeamAuditLogs(ctx, store.ListTeamAuditLogsParams{
		TeamID: in.TeamID, Target: in.Target, Subject: in.Subject,
		Q: in.Q, Action: in.Action, Since: optional(in.Since), Until: optional(in.Until),
		Lim: in.Limit, Off: in.Offset,
	})
	if err != nil {
		return nil, err
	}
	total, err := q.CountTeamAuditLogs(ctx, store.CountTeamAuditLogsParams{
		TeamID: in.TeamID, Target: in.Target, Subject: in.Subject,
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
	detail := audit.Detail{}
	err := json.Unmarshal(row.Detail, &detail)
	return AuditLogOut{
		ID: row.ID, At: row.At, ActorID: row.ActorID, ActorName: row.ActorName,
		ImpersonatorID: row.ImpersonatorID, ImpersonatorName: row.ImpersonatorName,
		Action: audit.Action(row.Action), Target: row.Target, IP: row.IP,
		RequestID: row.RequestID, TraceID: row.TraceID, TeamID: row.TeamID,
		ActorClientID: row.ActorClientID, EndUserSubject: row.EndUserSubject,
		Detail: detail,
	}, err
}

// export streams the records a filter selects as JSON Lines, oldest first,
// page by page, so that a year of records is kept before retention removes it.
func export(d *module.Deps, a *api.API) func(context.Context, *api.Request, *listInput) (*huma.StreamResponse, error) {
	return func(ctx context.Context, r *api.Request, in *listInput) (*huma.StreamResponse, error) {
		teamID, err := parseOptionalUUID(in.TeamID)
		if err != nil {
			return nil, err
		}
		filter := store.ExportAuditLogsParams{
			TeamID: teamID, Target: in.Target, Subject: in.Subject,
			Q: in.Q, Action: in.Action, Since: optional(in.Since), Until: optional(in.Until), Lim: exportBatch,
		}
		if err := d.Audit.Record(ctx, r.Tx, r.Actor, "audit.export", "", audit.Detail{
			"q": in.Q, "action": in.Action, "target": in.Target, "subject": in.Subject, "team_id": teamID,
			"since": filter.Since, "until": filter.Until,
		}); err != nil {
			return nil, err
		}
		return &huma.StreamResponse{Body: func(hctx huma.Context) {
			hctx.SetHeader("Content-Type", "application/x-ndjson")
			hctx.SetHeader("Content-Disposition", `attachment; filename="audit.jsonl"`)
			writer := hctx.BodyWriter()
			encoder := json.NewEncoder(writer)
			pool := a.ReadPool()
			if pool == nil {
				pool = d.Pool
			}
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
	return &module.Module{
		Name:    "audit",
		Actions: []string{"audit.export"},
		Routes: func(a *api.API) {
			api.Register(a, api.Operation(http.MethodGet, "/v1/audit", "list_audit_logs", "audit"),
				api.Require("audit:read"), list)
			exported := api.Operation(http.MethodGet, "/v1/audit/export", "export_audit_logs", "audit")
			exported.Description = "The records the filters select, oldest first, as JSON Lines."
			api.Register(a, exported, api.Require("audit:read"), export(d, a))
			teamAudit := api.Operation(http.MethodGet, "/v1/teams/{team_id}/audit", "list_team_audit_logs", "audit")
			teamAudit.Description = "Audit records scoped strictly to one team, for team admins/owners and auditors."
			api.Register(a, teamAudit, api.Scoped("teams:read", "audit:read"), listTeam)
		},
		Settings:    []settings.Entry{Section},
		Permissions: []authz.Permission{{Name: "audit:read", Description: "Read the audit log."}},
		Grants:      map[string][]string{"admin": {"audit:read"}, "auditor": {"audit:read"}},
		Jobs:        []jobs.Kind{{Name: "audit.prune", Every: time.Hour, Priority: jobs.PriorityLow, Run: prune(d)}},
	}
}
