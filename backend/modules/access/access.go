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
	"slices"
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
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

const (
	ticketTTL = 60 * time.Second
	// What the platform's pages call a workspace's sidecar with.
	tokenTTL        = 15 * time.Minute
	keyActivity     = "activity"
	keyWsActivity   = "ws_activity"
	keyConnected    = "connected"
	keyDisconnected = "disconnected"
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
	principals *user.PrincipalCache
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
	if d != nil && d.Bus != nil {
		a.principals = user.NewPrincipalCache(d.Bus)
	}
	d.Metrics.MustRegister(a.authorizations)
	workers.Serve(fleet, a.authorize)
	workers.Serve(fleet, a.observed)
	return a
}

// touchKey notes workspace observations in a Valkey hash. Buffered in Valkey:
// every worker reports every half a minute, which must not each write to PostgreSQL.
func (a *Access) touchKey(ctx context.Context, name, now string, ids ...string) error {
	if len(ids) == 0 {
		return nil
	}
	client := a.d.Bus.Client
	fields := client.B().Hset().Key(a.d.Bus.Key(name)).FieldValue()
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

func parseTimeMap(raw map[string]string) map[string]time.Time {
	out := make(map[string]time.Time, len(raw))
	for id, unix := range raw {
		if seconds, err := strconv.ParseInt(unix, 10, 64); err == nil {
			out[id] = time.Unix(seconds, 0)
		}
	}
	return out
}

func resolveActivityBatch(totalRaw, wsRaw, connRaw, disconnRaw map[string]string) workspace.ActivityBatch {
	connected := make([]string, 0, len(connRaw))
	for id := range connRaw {
		connected = append(connected, id)
	}
	// Across HA agent replicas on the same worker, any active connection wins
	// over another replica reporting zero connections.
	disconnected := map[string]time.Time{}
	for id, unix := range disconnRaw {
		if _, ok := connRaw[id]; ok {
			continue
		}
		if seconds, err := strconv.ParseInt(unix, 10, 64); err == nil {
			disconnected[id] = time.Unix(seconds, 0)
		}
	}
	return workspace.ActivityBatch{
		Total:        parseTimeMap(totalRaw),
		Workspace:    parseTimeMap(wsRaw),
		Connected:    connected,
		Disconnected: disconnected,
	}
}

func (a *Access) forgetKey(ctx context.Context, name string, seen map[string]string) error {
	if len(seen) == 0 {
		return nil
	}
	args := make([]string, 0, 2*len(seen))
	for id, at := range seen {
		args = append(args, id, at)
	}
	return forget.Exec(ctx, a.d.Bus.Client, []string{a.d.Bus.Key(name)}, args).Error()
}

// sweep records the buffered activity and has the workspaces left idle,
// disconnected, or past their max runtime stopped.
func (a *Access) sweep(ctx context.Context, job *jobs.Job) error {
	client := a.d.Bus.Client
	read := func(name string) (map[string]string, error) {
		return client.Do(ctx, client.B().Hgetall().Key(a.d.Bus.Key(name)).Build()).AsStrMap()
	}
	totalRaw, err := read(keyActivity)
	if err != nil {
		return err
	}
	wsRaw, err := read(keyWsActivity)
	if err != nil {
		return err
	}
	connRaw, err := read(keyConnected)
	if err != nil {
		return err
	}
	disconnRaw, err := read(keyDisconnected)
	if err != nil {
		return err
	}
	batch := resolveActivityBatch(totalRaw, wsRaw, connRaw, disconnRaw)
	recorded := len(totalRaw)
	for id := range wsRaw {
		if _, ok := totalRaw[id]; !ok {
			recorded++
		}
	}
	err = db.In(ctx, a.d.Pool, func(tx *db.Tx) error {
		if err := a.workspaces.RecordActivity(ctx, tx, batch); err != nil {
			return err
		}
		stopped, err := a.workspaces.StopIdle(ctx, tx)
		job.Result = map[string]int{"recorded": recorded, "stopped": stopped}
		return err
	})
	if err != nil {
		return err
	}
	for _, item := range []struct {
		key string
		raw map[string]string
	}{
		{keyActivity, totalRaw},
		{keyWsActivity, wsRaw},
		{keyConnected, connRaw},
		{keyDisconnected, disconnRaw},
	} {
		if err := a.forgetKey(ctx, item.key, item.raw); err != nil {
			return err
		}
	}
	return nil
}

// authorize decides whether a request to a workspace may pass; the gateway
// of the workspace's worker asks. The first request carries a ticket in its
// query string, which is traded for a session cookie scoped to that
// workspace's host. Any one credential that admits the request is enough.
func (a *Access) authorize(ctx context.Context, worker uuid.UUID, in *workerv1.Authorize) (*workerv1.Authorized, error) {
	out, err := a.decide(ctx, worker, in)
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

type candidate struct {
	held     held
	isTicket bool
}

func (a *Access) decide(ctx context.Context, worker uuid.UUID, in *workerv1.Authorize) (*workerv1.Authorized, error) {
	denied := &workerv1.Authorized{}
	// Verify token signatures before touching the database so forged or
	// expired gateway requests cost no queries.
	var candidates [3]candidate
	n := 0
	for i, credential := range [3]string{in.Ticket, in.Session, in.Token} {
		if credential == "" {
			continue
		}
		if h, ok := a.holder(in.Workspace, credential); ok {
			candidates[n] = candidate{held: h, isTicket: i == 0}
			n++
		}
	}
	if n == 0 {
		return denied, nil
	}
	ws, err := a.workspaces.Get(ctx, a.d.Pool, in.Workspace)
	if db.IsNotFound(err) || err == nil && (ws.Workspace.WorkerID != worker || ws.Workspace.DeletedAt != nil) {
		return denied, nil
	}
	if err != nil {
		return nil, err
	}
	for _, c := range candidates[:n] {
		ok, err := a.admits(ctx, ws, c.held.account)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		out := &workerv1.Authorized{Allowed: true, ExpiresAt: c.held.expires.UnixMilli()}
		if c.isTicket {
			out.SetCookie = a.session(ws, c.held.account).String()
		}
		return out, nil
	}
	return denied, nil
}

// held is whom a token of a workspace was issued to, and until when.
type held struct {
	account uuid.UUID
	expires time.Time
}

// holder is whom a token of the workspace was issued to; a token that is
// forged, expired or for another workspace has none.
func (a *Access) holder(workspaceID, token string) (held, bool) {
	claims, err := a.d.Signer.DecodeClaims(Audience(workspaceID), token)
	if err != nil {
		return held{}, false
	}
	id, err := uuid.Parse(claims.Subject)
	return held{account: id, expires: claims.Expires}, err == nil
}

// admits tells whether an account is active and still allowed to open the
// workspace. It reads autocommit on the pool with no transaction.
func (a *Access) admits(ctx context.Context, ws workspace.Workspace, account uuid.UUID) (bool, error) {
	var (
		principal *authz.Principal
		err       error
	)
	if a.principals != nil {
		principal, err = a.principals.Get(ctx, a.d.Pool, account)
	} else {
		principal, err = user.PrincipalOf(ctx, a.d.Pool, account)
	}
	if _, gone := errors.AsType[*apierr.Error](err); gone {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if principal.Can(workspace.Manage) || principal.Can(team.Manage) {
		return true, nil
	}
	level, err := team.LevelIn(ctx, a.d.Pool, ws.Workspace.TeamID, principal.ID)
	if err != nil {
		return false, err
	}
	own := ws.Workspace.CreatedBy != nil && *ws.Workspace.CreatedBy == principal.ID
	return level >= team.Admin || level == team.Member && own, nil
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

type observedActivity struct {
	total        []string
	workspace    []string
	connected    []string
	disconnected []string
	all          []string
}

func classifyActivity(activity *workerv1.Activity, threshold uint64) observedActivity {
	var out observedActivity
	if activity == nil {
		return out
	}
	seen := map[string]struct{}{}
	add := func(id string) {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			out.all = append(out.all, id)
		}
	}
	for id, n := range activity.Bytes {
		if n >= threshold {
			out.total = append(out.total, id)
			add(id)
		}
	}
	// Legacy agents only send total bytes; treat them as workspace traffic too
	// so un-upgraded agents do not starve strict-idle teams during rollout.
	strictCapable := len(activity.ActiveConnections) > 0 || len(activity.WsBytes) > 0
	if !strictCapable {
		out.workspace = slices.Clone(out.total)
		return out
	}
	wsActive := map[string]struct{}{}
	for id, n := range activity.WsBytes {
		if n >= threshold {
			out.workspace = append(out.workspace, id)
			wsActive[id] = struct{}{}
			add(id)
		}
	}
	connActive := map[string]struct{}{}
	for id, conns := range activity.ActiveConnections {
		if conns > 0 {
			connActive[id] = struct{}{}
		}
	}
	// Direct workspace traffic above threshold also counts as connected so
	// short-lived HTTP apps without persistent WebSockets are not marked idle.
	for id := range wsActive {
		connActive[id] = struct{}{}
	}
	for id := range connActive {
		out.connected = append(out.connected, id)
		add(id)
	}
	for id, conns := range activity.ActiveConnections {
		if conns == 0 {
			if _, ok := connActive[id]; !ok {
				out.disconnected = append(out.disconnected, id)
				add(id)
			}
		}
	}
	return out
}

// observed records the activity a worker's gateway saw: workspaces that
// passed enough traffic to tell a person at work from an idle browser tab,
// plus active user connection state for strict-idle teams.
func (a *Access) observed(ctx context.Context, worker uuid.UUID, activity *workerv1.Activity) (proto.Message, error) {
	threshold := uint64(Section.Of(a.d.Settings).ActivityBytes)
	obs := classifyActivity(activity, threshold)
	if len(obs.all) == 0 {
		return nil, nil
	}
	ours, err := a.workspaces.OnWorker(ctx, a.d.Pool, worker, obs.all)
	if err != nil || len(ours) == 0 {
		return nil, err
	}
	allowed := make(map[string]struct{}, len(ours))
	for _, id := range ours {
		allowed[id] = struct{}{}
	}
	keep := func(ids []string) []string {
		var kept []string
		for _, id := range ids {
			if _, ok := allowed[id]; ok {
				kept = append(kept, id)
			}
		}
		return kept
	}
	now := strconv.FormatInt(time.Now().Unix(), 10)
	for _, entry := range []struct {
		key string
		ids []string
	}{
		{keyActivity, keep(obs.total)},
		{keyWsActivity, keep(obs.workspace)},
		{keyConnected, keep(obs.connected)},
		{keyDisconnected, keep(obs.disconnected)},
	} {
		if err := a.touchKey(ctx, entry.key, now, entry.ids...); err != nil {
			return nil, err
		}
	}
	return nil, nil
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
