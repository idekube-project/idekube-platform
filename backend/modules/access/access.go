// Package access decides who reaches a running workspace and notices who
// uses one: it signs people into workspaces, answers the gateways that ask
// whether a request may pass, and records the activity they see, which has
// workspaces left idle stopped.
package access

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/valkey-io/valkey-go"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/security"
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
	ticketKeyPrefix = "ws_ticket"

	activityKeyTTL    = 24 * time.Hour
	valkeyScanCount   = 500
	valkeyForgetBatch = 500
)

type Settings struct {
	SessionTTLS    int    `json:"session_ttl_s" unit:"seconds" minimum:"60" doc:"How long an opened workspace stays open before it asks to sign in again, in seconds."`
	ActivityBytes  int64  `json:"activity_bytes" unit:"bytes" advanced:"true" minimum:"0" doc:"Bytes a workspace must exchange through its gateway within half a minute to count as in use. Keep-alives of a browser tab nobody looks at stay below it."`
	CookieSameSite string `json:"cookie_same_site" enum:"lax,none" advanced:"true" doc:"SameSite attribute of the idekube_ws cookie. Default 'lax' protects against cross-site embedding; set 'none' (emits SameSite=None; Secure; Partitioned on HTTPS) when workspaces are embedded in cross-origin iframes."`
}

var Section = settings.New("access", "Workspace access", func() Settings {
	return Settings{SessionTTLS: 12 * 3600, ActivityBytes: 8192, CookieSameSite: "lax"}
})

// Audience is what a workspace's tickets, session cookies and tokens are
// signed for: they open that workspace and no other.
func Audience(id string) string { return "ws:" + id }

type Access struct {
	d          *module.Deps
	workspaces *workspace.Workspaces
	principals *user.PrincipalCache
	sessions   *user.Sessions
	api        atomic.Pointer[api.API]
	log        *slog.Logger
	// What the gateways were told.
	authorizations *prometheus.CounterVec
}

func New(d *module.Deps, workspaces *workspace.Workspaces, fleet *workers.Workers) *Access {
	a := &Access{
		d: d, workspaces: workspaces, log: logging.For("access"),
		authorizations: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "idekube_workspace_authorizations_total",
			Help: "Requests to workspaces the control plane decided about, for the gateways",
		}, []string{"result"}),
	}
	if d != nil && d.Bus != nil {
		a.principals = user.NewPrincipalCache(d.Bus)
		a.sessions = user.NewSessions(d.Bus, d.Signer)
	}
	d.Metrics.MustRegister(a.authorizations)
	workers.Serve(fleet, a.authorize)
	workers.Serve(fleet, a.observed)
	return a
}

func (a *Access) readPool() *pgxpool.Pool {
	if r := a.api.Load(); r != nil {
		return r.ReadPool()
	}
	if a.d != nil {
		return a.d.Pool
	}
	return nil
}

// touchKey notes workspace observations in a Valkey hash and attaches a fallback
// TTL so abandoned keys expire cleanly if sweeps stop.
func (a *Access) touchKey(ctx context.Context, name, now string, ids ...string) error {
	if len(ids) == 0 {
		return nil
	}
	client := a.d.Bus.Client
	key := a.d.Bus.Key(name)
	fields := client.B().Hset().Key(key).FieldValue()
	for _, id := range ids {
		fields = fields.FieldValue(id, now)
	}
	for _, resp := range client.DoMulti(ctx,
		fields.Build(),
		client.B().Expire().Key(key).Seconds(int64(activityKeyTTL.Seconds())).Build(),
	) {
		if err := resp.Error(); err != nil {
			return err
		}
	}
	return nil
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

func (a *Access) hscanAll(ctx context.Context, name string) (map[string]string, error) {
	client := a.d.Bus.Client
	key := a.d.Bus.Key(name)
	out := map[string]string{}
	var cursor uint64
	for {
		entry, err := client.Do(ctx, client.B().Hscan().Key(key).Cursor(cursor).Count(valkeyScanCount).Build()).AsScanEntry()
		if err != nil {
			return nil, err
		}
		for i := 0; i+1 < len(entry.Elements); i += 2 {
			out[entry.Elements[i]] = entry.Elements[i+1]
		}
		cursor = entry.Cursor
		if cursor == 0 {
			return out, nil
		}
	}
}

func chunkForgetArgs(seen map[string]string, batchSize int) [][]string {
	if len(seen) == 0 {
		return nil
	}
	if batchSize <= 0 {
		batchSize = valkeyForgetBatch
	}
	chunks := make([][]string, 0, (len(seen)+batchSize-1)/batchSize)
	cur := make([]string, 0, min(len(seen), batchSize)*2)
	for id, at := range seen {
		cur = append(cur, id, at)
		if len(cur) >= batchSize*2 {
			chunks = append(chunks, cur)
			cur = make([]string, 0, batchSize*2)
		}
	}
	if len(cur) > 0 {
		chunks = append(chunks, cur)
	}
	return chunks
}

func (a *Access) forgetKey(ctx context.Context, name string, seen map[string]string) error {
	if len(seen) == 0 {
		return nil
	}
	keys := []string{a.d.Bus.Key(name)}
	for _, args := range chunkForgetArgs(seen, valkeyForgetBatch) {
		if err := forget.Exec(ctx, a.d.Bus.Client, keys, args).Error(); err != nil {
			return err
		}
	}
	return nil
}

// sweep records the buffered activity and has the workspaces left idle,
// disconnected, or past their max runtime stopped.
func (a *Access) sweep(ctx context.Context, job *jobs.Job) error {
	totalRaw, err := a.hscanAll(ctx, keyActivity)
	if err != nil {
		return err
	}
	wsRaw, err := a.hscanAll(ctx, keyWsActivity)
	if err != nil {
		return err
	}
	connRaw, err := a.hscanAll(ctx, keyConnected)
	if err != nil {
		return err
	}
	disconnRaw, err := a.hscanAll(ctx, keyDisconnected)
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
	if len(batch.Total) > 0 || len(batch.Workspace) > 0 || len(batch.Connected) > 0 || len(batch.Disconnected) > 0 {
		if err := db.In(ctx, a.d.Pool, func(tx *db.Tx) error {
			return a.workspaces.RecordActivity(ctx, tx, batch)
		}); err != nil {
			return err
		}
	}
	stopped, err := a.workspaces.StopIdleBatched(ctx)
	job.Result = map[string]int{"recorded": recorded, "stopped": stopped}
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

// accessMeta binds workspace tickets, cookies and sidecar tokens to the
// account's credentials_version and sign-in session ID (plus a single-use
// ticket ID for tickets), packed into Claims.Session as "v<ver>|<sid>[|<jti>]",
// alongside any impersonator claim carried in Claims.Actor.
type accessMeta struct {
	credVersion  int64
	hasVersion   bool
	sessionID    string
	ticketID     string
	impersonator *security.Actor
}

func encodeAccessMeta(credVersion int64, sessionID, ticketID string) string {
	base := "v" + strconv.FormatInt(credVersion, 10) + "|" + sessionID
	if ticketID != "" {
		return base + "|" + ticketID
	}
	return base
}

func decodeAccessMeta(raw string) (accessMeta, bool) {
	if raw == "" {
		// Tokens minted before session/version binding remain valid until expiry.
		return accessMeta{}, true
	}
	parts := strings.Split(raw, "|")
	if len(parts) < 2 || len(parts) > 3 || !strings.HasPrefix(parts[0], "v") {
		return accessMeta{}, false
	}
	ver, err := strconv.ParseInt(parts[0][1:], 10, 64)
	if err != nil {
		return accessMeta{}, false
	}
	meta := accessMeta{credVersion: ver, hasVersion: true, sessionID: parts[1]}
	if len(parts) == 3 {
		meta.ticketID = parts[2]
	}
	return meta, true
}

func (a *Access) ticketKey(jti string) string {
	return a.d.Bus.Key(ticketKeyPrefix, jti)
}

func (a *Access) registerTicket(ctx context.Context, jti string) error {
	if jti == "" || a.d == nil || a.d.Bus == nil || a.d.Bus.Client == nil {
		return nil
	}
	c := a.d.Bus.Client
	return c.Do(ctx, c.B().Set().Key(a.ticketKey(jti)).Value("1").ExSeconds(int64(ticketTTL.Seconds())).Build()).Error()
}

func (a *Access) consumeTicket(ctx context.Context, jti string) bool {
	if jti == "" || a.d == nil || a.d.Bus == nil || a.d.Bus.Client == nil {
		return true
	}
	c := a.d.Bus.Client
	_, err := c.Do(ctx, c.B().Getdel().Key(a.ticketKey(jti)).Build()).ToString()
	if err == nil {
		return true
	}
	if valkey.IsValkeyNil(err) {
		return false
	}
	// Fall back to stateless short-TTL verification only when Valkey is down.
	if a.log != nil {
		a.log.WarnContext(ctx, "consuming single-use workspace ticket failed; falling back to short-TTL verification", "error", err)
	}
	return true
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
	ws, err := a.lookupWorkspace(ctx, in.Workspace)
	if db.IsNotFound(err) || err == nil && (ws.Workspace.WorkerID != worker || ws.Workspace.DeletedAt != nil) {
		return denied, nil
	}
	if err != nil {
		return nil, err
	}
	for _, c := range candidates[:n] {
		ok, err := a.admits(ctx, ws, c.held)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if c.isTicket && !a.consumeTicket(ctx, c.held.meta.ticketID) {
			continue
		}
		expires := c.held.expires
		if c.held.meta.impersonator != nil {
			if until := time.Unix(c.held.meta.impersonator.Until, 0); until.Before(expires) {
				expires = until
			}
		}
		out := &workerv1.Authorized{Allowed: true, ExpiresAt: expires.UnixMilli()}
		if c.isTicket {
			out.SetCookie = a.session(ws, c.held.account, c.held.meta).String()
		}
		return out, nil
	}
	return denied, nil
}

// lookupWorkspace performs a lightweight 2-table primary PK lookup for gateway
// authorization, replacing the 5-table GetWorkspace JOIN on the ext_authz hot
// path while preserving primary-pool read authority.
func (a *Access) lookupWorkspace(ctx context.Context, id string) (workspace.Workspace, error) {
	var ws workspace.Workspace
	err := a.d.Pool.QueryRow(ctx, `
		SELECT w.id, w.worker_id, w.team_id, w.created_by, w.deleted_at, k.name, k.scheme
		FROM workspaces w
		JOIN workers k ON k.id = w.worker_id
		WHERE w.id = $1`, id).Scan(
		&ws.Workspace.ID,
		&ws.Workspace.WorkerID,
		&ws.Workspace.TeamID,
		&ws.Workspace.CreatedBy,
		&ws.Workspace.DeletedAt,
		&ws.Worker.Name,
		&ws.Worker.Scheme,
	)
	return ws, err
}

// held is whom a token of a workspace was issued to, its binding metadata, and until when.
type held struct {
	account uuid.UUID
	expires time.Time
	meta    accessMeta
}

// holder is whom a token of the workspace was issued to; a token that is
// forged, expired or for another workspace has none.
func (a *Access) holder(workspaceID, token string) (held, bool) {
	claims, err := a.d.Signer.DecodeClaims(Audience(workspaceID), token)
	if err != nil {
		return held{}, false
	}
	id, err := uuid.Parse(claims.Subject)
	if err != nil {
		return held{}, false
	}
	meta, ok := decodeAccessMeta(claims.Session)
	if !ok {
		return held{}, false
	}
	meta.impersonator = claims.Actor
	return held{account: id, expires: claims.Expires, meta: meta}, true
}

func (a *Access) principalAndVersion(ctx context.Context, q db.DBTX, account uuid.UUID, minVersion *int64) (*authz.Principal, int64, error) {
	if a.principals != nil {
		return a.principals.GetVersionMin(ctx, q, account, minVersion)
	}
	return user.PrincipalWithVersion(ctx, q, account)
}

func (a *Access) sessionActive(ctx context.Context, account uuid.UUID, sessionID string, liveVersion int64, claimVersion *int64) (bool, error) {
	if sessionID == "" || a.sessions == nil {
		return true, nil
	}
	return a.sessions.Verify(ctx, account, sessionID, liveVersion, claimVersion, false)
}

// admits tells whether an account is active, its bound credentials version,
// sign-in session, and any impersonator are still valid, and it is still
// allowed to open the workspace. It reads autocommit on the primary pool with
// no transaction so replication lag cannot poison PrincipalCache or admit
// revoked access.
func (a *Access) admits(ctx context.Context, ws workspace.Workspace, h held) (bool, error) {
	pool := a.d.Pool
	var minVersion *int64
	if h.meta.hasVersion {
		v := h.meta.credVersion
		minVersion = &v
	}
	principal, version, err := a.principalAndVersion(ctx, pool, h.account, minVersion)
	if _, gone := errors.AsType[*apierr.Error](err); gone {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if h.meta.hasVersion && version != h.meta.credVersion {
		return false, nil
	}
	if h.meta.sessionID != "" {
		var claimVer *int64
		if h.meta.hasVersion {
			v := h.meta.credVersion
			claimVer = &v
		}
		active, err := a.sessionActive(ctx, h.account, h.meta.sessionID, version, claimVer)
		if err != nil {
			return false, err
		}
		if !active {
			return false, nil
		}
	}
	if h.meta.impersonator != nil {
		_, err := user.VerifyImpersonator(ctx, pool, nil, a.sessions, h.meta.impersonator, principal, true)
		if _, gone := errors.AsType[*apierr.Error](err); gone {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	if principal.Can(workspace.Manage) || principal.Can(team.Manage) {
		return true, nil
	}
	level, err := team.LevelIn(ctx, pool, ws.Workspace.TeamID, principal.ID)
	if err != nil {
		return false, err
	}
	own := ws.Workspace.CreatedBy != nil && *ws.Workspace.CreatedBy == principal.ID
	return level >= team.Admin || level == team.Member && own, nil
}

// session is the cookie a ticket is traded for, preserving the ticket's
// credentials_version, sign-in session, and impersonator binding.
func (a *Access) session(ws workspace.Workspace, account uuid.UUID, meta accessMeta) *http.Cookie {
	cfg := Section.Of(a.d.Settings)
	ttl := time.Duration(cfg.SessionTTLS) * time.Second
	if meta.impersonator != nil {
		ttl = max(time.Second, min(ttl, time.Until(time.Unix(meta.impersonator.Until, 0))))
	}
	var value string
	if meta.hasVersion || meta.impersonator != nil {
		session := ""
		if meta.hasVersion {
			session = encodeAccessMeta(meta.credVersion, meta.sessionID, "")
		}
		value = a.d.Signer.EncodeClaims(Audience(ws.Workspace.ID), security.Claims{
			Subject: account.String(),
			Session: session,
			Actor:   meta.impersonator,
		}, ttl)
	} else {
		value = a.d.Signer.Encode(Audience(ws.Workspace.ID), account.String(), ttl)
	}
	sameSite := http.SameSiteLaxMode
	secure := ws.Worker.Scheme == "https"
	partitioned := false
	if cfg.CookieSameSite == "none" {
		if ws.Worker.Scheme == "https" {
			sameSite = http.SameSiteNoneMode
			secure = true
			partitioned = true
		} else if a.log != nil {
			// Browsers reject SameSite=None without Secure on plain HTTP; fall back safely to Lax.
			a.log.Warn("cookie_same_site=none ignored on non-HTTPS worker; falling back to Lax",
				"worker", ws.Worker.Name)
		}
	}
	return &http.Cookie{
		Name:        worker.SessionCookie,
		Value:       value,
		MaxAge:      int(ttl.Seconds()),
		Path:        "/",
		HttpOnly:    true,
		SameSite:    sameSite,
		Secure:      secure,
		Partitioned: partitioned,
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
	ours, err := a.workspaces.OnWorker(ctx, a.readPool(), worker, obs.all)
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

func actorFromPrincipal(p *authz.Principal) *security.Actor {
	if p == nil || p.Impersonator == nil {
		return nil
	}
	var ver *int64
	if p.Impersonator.CredentialsVersion != nil {
		v := *p.Impersonator.CredentialsVersion
		ver = &v
	}
	return &security.Actor{
		Subject:            p.Impersonator.ID.String(),
		Username:           p.Impersonator.Username,
		Until:              p.Impersonator.Until.Unix(),
		Session:            p.Impersonator.Session,
		CredentialsVersion: ver,
	}
}

func (a *Access) routes(r *api.API) {
	a.api.Store(r)
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "Workspaces") }
	writeScope := api.Scoped("workspaces:write", workspace.Manage)

	api.Register(r, op(http.MethodPost, "/v1/workspaces/{workspace_id}/session", "open_workspace"), writeScope,
		func(ctx context.Context, r *api.Request, in *struct {
			workspace.WorkspacePath
			Body SessionRequest
		},
		) (*api.Body[SessionOut], error) {
			ws, err := a.workspaces.Find(ctx, r.Tx, r.Actor, in.WorkspaceID, true)
			if err != nil {
				return nil, err
			}
			opened, err := a.openURL(ctx, r.Tx, r.Actor, ws, in.Body.Path)
			return api.Reply(SessionOut{URL: opened}), err
		})

	api.Register(r, op(http.MethodPost, "/v1/workspaces/{workspace_id}/token", "workspace_token"), writeScope,
		func(ctx context.Context, r *api.Request, in *workspace.WorkspacePath) (*api.Body[WorkspaceToken], error) {
			ws, err := a.workspaces.Find(ctx, r.Tx, r.Actor, in.WorkspaceID, true)
			if err != nil {
				return nil, err
			}
			base := workspace.URL(ws.Workspace.ID, ws.Worker)
			if base == nil {
				return nil, apierr.BadRequest("workspace_domain_unset", "no workspace domain is configured")
			}
			_, version, err := user.PrincipalWithVersion(ctx, r.Tx, r.Actor.ID)
			if err != nil {
				return nil, err
			}
			ttl := tokenTTL
			wsActor := actorFromPrincipal(r.Actor)
			if wsActor != nil {
				ttl = min(ttl, time.Until(time.Unix(wsActor.Until, 0)))
				if ttl < time.Second {
					return nil, apierr.Unauthorized("invalid_token", "invalid or expired token")
				}
			}
			expires := time.Now().Add(ttl)
			meta := encodeAccessMeta(version, r.Actor.Session, "")
			return api.Reply(WorkspaceToken{
				Token: a.d.Signer.EncodeClaims(Audience(ws.Workspace.ID), security.Claims{
					Subject: r.Actor.ID.String(),
					Session: meta,
					Actor:   wsActor,
				}, ttl),
				URL: strings.TrimSuffix(*base, "/"), ExpiresAt: expires,
			}), nil
		})
}

// openURL signs the actor into a workspace: the URL carries a short-lived
// single-use ticket bound to the actor's credentials version, sign-in session,
// and any impersonator, which the ingress auth endpoint trades for a session cookie.
func (a *Access) openURL(ctx context.Context, q db.DBTX, actor *authz.Principal, ws workspace.Workspace, path string) (string, error) {
	w := ws.Workspace
	base := workspace.URL(w.ID, ws.Worker)
	if base == nil {
		return "", apierr.BadRequest("workspace_domain_unset", "no workspace domain is configured")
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
	_, version, err := user.PrincipalWithVersion(ctx, q, actor.ID)
	if err != nil {
		return "", err
	}
	ttl := ticketTTL
	wsActor := actorFromPrincipal(actor)
	if wsActor != nil {
		ttl = min(ttl, time.Until(time.Unix(wsActor.Until, 0)))
		if ttl < time.Second {
			return "", apierr.Unauthorized("invalid_token", "invalid or expired token")
		}
	}
	jti := security.Token(16)
	if err := a.registerTicket(ctx, jti); err != nil {
		return "", err
	}
	ticket := a.d.Signer.EncodeClaims(Audience(w.ID), security.Claims{
		Subject: actor.ID.String(),
		Session: encodeAccessMeta(version, actor.Session, jti),
		Actor:   wsActor,
	}, ttl)
	query = append(query, worker.TicketParam+"="+url.QueryEscape(ticket))
	served, _ := url.Parse(*base)
	return served.Scheme + "://" + served.Host + target.EscapedPath() + "?" + strings.Join(query, "&"), nil
}

func (a *Access) Module() *module.Module {
	return &module.Module{
		Name:     "access",
		Routes:   a.routes,
		Settings: []settings.Entry{Section},
		Jobs:     []jobs.Kind{{Name: "access.sweep_idle", Every: time.Minute, Priority: jobs.PriorityHigh, Run: a.sweep}},
	}
}
