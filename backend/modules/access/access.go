// Package access decides who reaches a running workspace and notices who
// uses one: it signs people into workspaces, answers the gateways that ask
// whether a request may pass, and records the activity they see, which has
// workspaces left idle stopped.
package access

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/valkey-io/valkey-go"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

const (
	ticketTTL = 60 * time.Second
	// What the platform's pages call a workspace's sidecar with.
	tokenTTL = 15 * time.Minute
)

type Settings struct {
	SessionTTLS   int   `json:"session_ttl_s" unit:"seconds" minimum:"60" doc:"How long an opened workspace stays open before it asks to sign in again, in seconds."`
	ActivityBytes int64 `json:"activity_bytes" unit:"bytes" advanced:"true" minimum:"0" doc:"Bytes a workspace must exchange through its gateway within half a minute to count as in use. Keep-alives of a browser tab nobody looks at stay below it."`
}

var Section = settings.New("access", "Workspace access", func() Settings {
	return Settings{SessionTTLS: 12 * 3600, ActivityBytes: 8192}
})

// Audience is what a workspace's tickets, session cookies and tokens are
// signed for: they open that workspace and no other.
func Audience(id string) string { return "ws:" + id }

type Access struct {
	d          *module.Deps
	workspaces *workspace.Workspaces
	// What the gateways were told.
	authorizations *prometheus.CounterVec
}

func New(d *module.Deps, workspaces *workspace.Workspaces, fleet *workers.Workers) *Access {
	a := &Access{d: d, workspaces: workspaces,
		authorizations: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "idekube_workspace_authorizations_total",
			Help: "Requests to workspaces the control plane decided about, for the gateways",
		}, []string{"result"}),
	}
	d.Metrics.MustRegister(a.authorizations)
	workers.Serve(fleet, a.authorize)
	workers.Serve(fleet, a.observed)
	return a
}

// touch notes that workspaces are in use. Buffered in Valkey: every worker
// reports every half a minute, which must not each write to PostgreSQL.
func (a *Access) touch(ctx context.Context, ids ...string) error {
	client := a.d.Bus.Client
	now := strconv.FormatInt(time.Now().Unix(), 10)
	fields := client.B().Hset().Key(a.d.Bus.Key("activity")).FieldValue()
	for _, id := range ids {
		fields = fields.FieldValue(id, now)
	}
	return client.Do(ctx, fields.Build()).Error()
}

// Deletes the activity entries that still hold what was read, so that newer
// activity recorded meanwhile survives.
var forget = valkey.NewLuaScript(`
for i = 1, #ARGV, 2 do
  if redis.call('HGET', KEYS[1], ARGV[i]) == ARGV[i + 1] then
    redis.call('HDEL', KEYS[1], ARGV[i])
  end
end
return 0`)

// sweep records the buffered activity and has the workspaces left idle
// for longer than their timeout stopped.
func (a *Access) sweep(ctx context.Context, job *jobs.Job) error {
	client := a.d.Bus.Client
	seen, err := client.Do(ctx, client.B().Hgetall().Key(a.d.Bus.Key("activity")).Build()).AsStrMap()
	if err != nil {
		return err
	}
	at := map[string]time.Time{}
	for id, unix := range seen {
		if seconds, err := strconv.ParseInt(unix, 10, 64); err == nil {
			at[id] = time.Unix(seconds, 0)
		}
	}
	err = db.In(ctx, a.d.Pool, func(tx *db.Tx) error {
		if err := a.workspaces.Active(ctx, tx, at); err != nil {
			return err
		}
		stopped, err := a.workspaces.StopIdle(ctx, tx)
		job.Result = map[string]int{"recorded": len(seen), "stopped": stopped}
		return err
	})
	if err != nil || len(seen) == 0 {
		return err
	}
	args := make([]string, 0, 2*len(seen))
	for id, at := range seen {
		args = append(args, id, at)
	}
	return forget.Exec(ctx, client, []string{a.d.Bus.Key("activity")}, args).Error()
}

// authorize decides whether a request to a workspace may pass; the gateway
// of the workspace's worker asks. The first request carries a ticket in its
// query string, which is traded for a session cookie scoped to that
// workspace's host. Any one credential that admits the request is enough.
func (a *Access) authorize(ctx context.Context, worker uuid.UUID, in *workerv1.Authorize) (*workerv1.Authorized, error) {
	denied := &workerv1.Authorized{}
	var out *workerv1.Authorized
	err := db.In(ctx, a.d.Pool, func(tx *db.Tx) error {
		ws, err := a.workspaces.Get(ctx, tx, in.Workspace)
		if db.IsNotFound(err) || err == nil && (ws.Workspace.WorkerID != worker || ws.Workspace.DeletedAt != nil) {
			out = denied
			return nil
		}
		if err != nil {
			return err
		}
		for _, credential := range []string{in.Ticket, in.Session, in.Token} {
			if credential == "" {
				continue
			}
			held, ok, err := a.admits(ctx, tx, ws, credential)
			if err != nil || !ok {
				if err != nil {
					return err
				}
				continue
			}
			out = &workerv1.Authorized{Allowed: true, ExpiresAt: held.expires.UnixMilli()}
			if credential == in.Ticket {
				out.SetCookie = a.session(ws, held.account).String()
			}
			return nil
		}
		out = denied
		return nil
	})
	result := "denied"
	switch {
	case err != nil:
		result = "error"
	case out.Allowed:
		result = "allowed"
	}
	a.authorizations.WithLabelValues(result).Inc()
	return out, err
}

// held is whom a token of a workspace was issued to, and until when.
type held struct {
	account uuid.UUID
	expires time.Time
}

// holder is whom a token of the workspace was issued to; a token that is
// forged, expired or for another workspace has none.
func (a *Access) holder(ws workspace.Workspace, token string) (held, bool) {
	claims, err := a.d.Signer.DecodeClaims(Audience(ws.Workspace.ID), token)
	if err != nil {
		return held{}, false
	}
	id, err := uuid.Parse(claims.Subject)
	return held{account: id, expires: claims.Expires}, err == nil
}

// admits tells whether a token is a live session of someone who may still
// open the workspace, and whose it is.
func (a *Access) admits(ctx context.Context, tx *db.Tx, ws workspace.Workspace, token string) (held, bool, error) {
	h, ok := a.holder(ws, token)
	if !ok {
		return h, false, nil
	}
	account, err := user.Get(ctx, tx, h.account, false)
	if _, gone := errors.AsType[*apierr.Error](err); gone || err == nil && account.Status != "active" {
		return h, false, nil
	}
	if err != nil {
		return h, false, err
	}
	principal, err := user.Principal(ctx, tx, account)
	if err != nil {
		return h, false, err
	}
	err = a.workspaces.MayOpen(ctx, tx, principal, ws)
	if _, refused := errors.AsType[*apierr.Error](err); refused {
		return h, false, nil
	}
	return h, err == nil, err
}

// session is the cookie a ticket is traded for.
func (a *Access) session(ws workspace.Workspace, account uuid.UUID) *http.Cookie {
	ttl := Section.Of(a.d.Settings).SessionTTLS
	return &http.Cookie{
		Name:     worker.SessionCookie,
		Value:    a.d.Signer.Encode(Audience(ws.Workspace.ID), account.String(), time.Duration(ttl)*time.Second),
		MaxAge:   ttl,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   ws.Worker.Scheme == "https",
	}
}

// observed records the activity a worker's gateway saw: workspaces that
// passed enough traffic to tell a person at work from an idle browser tab.
func (a *Access) observed(ctx context.Context, worker uuid.UUID, activity *workerv1.Activity) (proto.Message, error) {
	threshold := uint64(Section.Of(a.d.Settings).ActivityBytes)
	var busy []string
	for id, n := range activity.Bytes {
		if n >= threshold {
			busy = append(busy, id)
		}
	}
	if len(busy) == 0 {
		return nil, nil
	}
	ours, err := a.workspaces.OnWorker(ctx, a.d.Pool, worker, busy)
	if err != nil || len(ours) == 0 {
		return nil, err
	}
	return nil, a.touch(ctx, ours...)
}

type SessionRequest struct {
	Path string `json:"path" required:"false" default:"/" doc:"Path inside the workspace to land on."`
}

// WorkspaceToken lets the platform's pages call a workspace's sidecar, in
// the X-Idekube-Token header, until it expires.
type WorkspaceToken struct {
	Token     string    `json:"token"`
	URL       string    `json:"url" doc:"Where the workspace is served, without a trailing slash."`
	ExpiresAt time.Time `json:"expires_at"`
}

type SessionOut struct {
	URL string `json:"url"`
}

func (a *Access) routes(r *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "Workspaces") }

	api.Register(r, op(http.MethodPost, "/v1/workspaces/{workspace_id}/session", "open_workspace"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			workspace.WorkspacePath
			Body SessionRequest
		},
		) (*api.Body[SessionOut], error) {
			ws, err := a.workspaces.Find(ctx, r.Tx, r.Actor, in.WorkspaceID, true)
			if err != nil {
				return nil, err
			}
			opened, err := a.openURL(r.Actor, ws, in.Body.Path)
			return api.Reply(SessionOut{URL: opened}), err
		})

	api.Register(r, op(http.MethodPost, "/v1/workspaces/{workspace_id}/token", "workspace_token"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *workspace.WorkspacePath) (*api.Body[WorkspaceToken], error) {
			ws, err := a.workspaces.Find(ctx, r.Tx, r.Actor, in.WorkspaceID, true)
			if err != nil {
				return nil, err
			}
			base := workspace.URL(ws.Workspace.ID, ws.Worker)
			if base == nil {
				return nil, apierr.BadRequest("workspace_domain_unset", "the workspace's worker serves no domain")
			}
			expires := time.Now().Add(tokenTTL)
			return api.Reply(WorkspaceToken{
				Token: a.d.Signer.Encode(Audience(ws.Workspace.ID), r.Actor.ID.String(), tokenTTL),
				URL:   strings.TrimSuffix(*base, "/"), ExpiresAt: expires,
			}), nil
		})
}

// openURL signs the actor into a workspace: the URL carries a short-lived
// ticket which the ingress auth endpoint trades for a session cookie.
func (a *Access) openURL(actor *authz.Principal, ws workspace.Workspace, path string) (string, error) {
	w := ws.Workspace
	base := workspace.URL(w.ID, ws.Worker)
	if base == nil {
		return "", apierr.BadRequest("workspace_domain_unset", "the workspace's worker serves no domain")
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		path = "/"
	}
	target, err := url.Parse(path)
	if err != nil {
		target = &url.URL{Path: "/"}
	}
	var query []string
	if target.RawQuery != "" {
		for pair := range strings.SplitSeq(target.RawQuery, "&") {
			key, value, _ := strings.Cut(pair, "=")
			key, _ = url.QueryUnescape(key)
			value, _ = url.QueryUnescape(value)
			query = append(query, url.QueryEscape(key)+"="+url.QueryEscape(value))
		}
	}
	ticket := a.d.Signer.Encode(Audience(w.ID), actor.ID.String(), ticketTTL)
	query = append(query, worker.TicketParam+"="+url.QueryEscape(ticket))
	served, _ := url.Parse(*base)
	return served.Scheme + "://" + served.Host + target.EscapedPath() + "?" + strings.Join(query, "&"), nil
}

func (a *Access) Module() *module.Module {
	return &module.Module{
		Name:     "access",
		Routes:   a.routes,
		Settings: []settings.Entry{Section},
		Jobs:     []jobs.Kind{{Name: "access.sweep_idle", Every: time.Minute, Run: a.sweep}},
	}
}
