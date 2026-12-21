package user

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/valkey-io/valkey-go"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/text"
)

// A session is one sign-in: a browser or a device. It lives in Valkey as
//
//	refresh:<digest of the refresh token>  {user, session}, expiring with the token
//	sessions:<user>                        hash of session -> Session
//
// and rotating the refresh token keeps the session. Revoking a session
// deletes both; an access token already issued stays valid until it expires.
// A session holds the account's credentials version it was made at, and
// refreshes only while the account's is the same: what ends every session
// of an account is the version going up, in PostgreSQL, and removing them
// from Valkey only tidies up.
//
// A rotated token is not deleted but marked, and lives on for a minute with
// its sealed successor: asked again, it gives the same successor even across
// secret-key rotation, so a client that lost the answer stays signed in.

type Session struct {
	ID        string    `json:"id"`
	Method    string    `json:"method"`
	IP        string    `json:"ip"`
	UserAgent string    `json:"user_agent"`
	CreatedAt time.Time `json:"created_at"`
	SeenAt    time.Time `json:"seen_at"`
	Current   bool      `json:"current" doc:"Whether the request was made with this session."`
}

type stored struct {
	Session
	Refresh   string `json:"refresh"`
	Version   int64  `json:"version"`
	KeptFrom  *int64 `json:"kept_from,omitempty"`
	ExpiresAt int64  `json:"expires_at,omitempty"`
	SeenUnix  int64  `json:"seen_unix,omitempty"`
	// Who acts as the account in the session, and until when it lasts,
	// whatever the refresh tokens' lifetime.
	Impersonator *security.Actor `json:"impersonator,omitempty"`
}

type grant struct {
	User    string `json:"user"`
	Session string `json:"session"`
	Rotated bool   `json:"rotated,omitempty"`
	// Base64url AES-GCM sealed successor token kept only for rotationGrace.
	Next string `json:"next,omitempty"`
}

const (
	rotationGrace      = time.Minute
	maxSessionsPerUser = 50
)

// storeSession saves a new refresh grant and session entry, prunes expired
// hash entries, enforces maxSessionsPerUser by evicting the least recently
// seen sessions, and returns evicted (session_id, refresh_digest) pairs for cleanup.
//
// KEYS: refresh key, user's sessions hash.
// ARGV: grant JSON, ttl seconds, session ID, meta JSON, now unix, max sessions.
var storeSession = valkey.NewLuaScript(`
redis.call('SET', KEYS[1], ARGV[1], 'EX', ARGV[2])
redis.call('HSET', KEYS[2], ARGV[3], ARGV[4])
local now = tonumber(ARGV[5])
local cap = tonumber(ARGV[6])
local ttl = tonumber(ARGV[2])
local all = redis.call('HGETALL', KEYS[2])
local live = {}
local evicted = {}
for i = 1, #all, 2 do
  local sid = all[i]
  local ok, item = pcall(cjson.decode, all[i + 1])
  if sid ~= ARGV[3] then
    if not ok or (item.expires_at and tonumber(item.expires_at) <= now) then
      redis.call('HDEL', KEYS[2], sid)
      table.insert(evicted, sid)
      if ok and item.refresh and item.refresh ~= '' then
        table.insert(evicted, item.refresh)
      else
        table.insert(evicted, '')
      end
    else
      local seen = tonumber(item.seen_unix) or 0
      table.insert(live, {sid = sid, seen = seen, refresh = item.refresh or ''})
    end
  end
end
if #live + 1 > cap then
  table.sort(live, function(a, b) return a.seen < b.seen end)
  local drop = (#live + 1) - cap
  for i = 1, drop do
    redis.call('HDEL', KEYS[2], live[i].sid)
    table.insert(evicted, live[i].sid)
    table.insert(evicted, live[i].refresh)
  end
end
if redis.call('TTL', KEYS[2]) < ttl then
  redis.call('EXPIRE', KEYS[2], ttl)
end
return evicted
`)

// rotate replaces a refresh token by its successor, once: a token already
// rotated changes nothing. It answers the token's grant, or nothing when the
// token or its session is gone.
//
// KEYS: the token's grant, its successor's, the user's sessions.
// ARGV: grace and lifetime in seconds, the successor's digest, the client's
// address, user agent, RFC3339 time, sealed successor token, now unix, and
// expires_at unix.
var rotate = valkey.NewLuaScript(`
local raw = redis.call('GET', KEYS[1])
if not raw then return false end
local grant = cjson.decode(raw)
local stored = redis.call('HGET', KEYS[3], grant.session)
if not stored then return false end
if not grant.rotated then
  redis.call('SET', KEYS[2], raw, 'EX', ARGV[2])
  grant.rotated = true
  grant.next = ARGV[7]
  redis.call('SET', KEYS[1], cjson.encode(grant), 'EX', ARGV[1])
  local meta = cjson.decode(stored)
  meta.refresh, meta.ip, meta.user_agent, meta.seen_at = ARGV[3], ARGV[4], ARGV[5], ARGV[6]
  meta.kept_from = nil
  meta.seen_unix = tonumber(ARGV[8])
  meta.expires_at = tonumber(ARGV[9])
  redis.call('HSET', KEYS[3], grant.session, cjson.encode(meta))
  local now = tonumber(ARGV[8])
  local all = redis.call('HGETALL', KEYS[3])
  for i = 1, #all, 2 do
    local sid = all[i]
    if sid ~= grant.session then
      local ok, item = pcall(cjson.decode, all[i + 1])
      if not ok or (item.expires_at and tonumber(item.expires_at) <= now) then
        redis.call('HDEL', KEYS[3], sid)
      end
    end
  end
  if redis.call('TTL', KEYS[3]) < tonumber(ARGV[2]) then
    redis.call('EXPIRE', KEYS[3], ARGV[2])
  end
end
return raw
`)

func (s *Sessions) refreshKey(digest string) string   { return s.bus.Key("refresh", digest) }
func (s *Sessions) sessionsKey(user uuid.UUID) string { return s.bus.Key("sessions", user.String()) }

// Sessions issues and revokes sign-in sessions.
type Sessions struct {
	client valkey.Client
	bus    *bus.Bus
	signer *security.Signer
}

func NewSessions(b *bus.Bus, signer *security.Signer) *Sessions {
	return &Sessions{client: b.Client, bus: b, signer: signer}
}

// Issue stores a new refresh token for a session of an account at a
// credentials version; an empty session starts one.
func (s *Sessions) Issue(ctx context.Context, user uuid.UUID, version int64, session, method string, ttl time.Duration) (string, string, error) {
	now := time.Now().UTC()
	meta := stored{Session: Session{ID: session, Method: method, CreatedAt: now}, Version: version}
	if session == "" {
		meta.ID = security.Token(12)
	} else if previous, err := s.get(ctx, user, session); err != nil {
		return "", "", err
	} else if previous != nil {
		meta.Method, meta.CreatedAt, meta.Impersonator = previous.Method, previous.CreatedAt, previous.Impersonator
	}
	return s.store(ctx, user, meta, ttl)
}

// Impersonate starts a session of an account for someone who acts as it
// until a time, at which it ends.
func (s *Sessions) Impersonate(ctx context.Context, user uuid.UUID, version int64, by security.Actor) (string, string, error) {
	meta := stored{
		Session: Session{ID: security.Token(12), Method: "impersonation", CreatedAt: time.Now().UTC()},
		Version: version, Impersonator: &by,
	}
	return s.store(ctx, user, meta, time.Until(time.Unix(by.Until, 0)))
}

func (s *Sessions) store(ctx context.Context, user uuid.UUID, meta stored, ttl time.Duration) (string, string, error) {
	now := time.Now().UTC()
	seconds := max(int64(1), int64(ttl.Seconds()))
	meta.SeenAt, meta.IP, meta.UserAgent = now, api.ClientIP(ctx), text.Clip(api.UserAgent(ctx), 256)
	meta.SeenUnix = now.Unix()
	meta.ExpiresAt = now.Unix() + seconds
	token := security.Token(32)
	meta.Refresh = hex.EncodeToString(security.Digest(token))
	value, _ := json.Marshal(grant{User: user.String(), Session: meta.ID})
	raw, _ := json.Marshal(meta)
	evicted, err := storeSession.Exec(ctx, s.client,
		[]string{s.refreshKey(meta.Refresh), s.sessionsKey(user)},
		[]string{
			string(value), strconv.FormatInt(seconds, 10), meta.ID, string(raw),
			strconv.FormatInt(now.Unix(), 10), strconv.Itoa(maxSessionsPerUser),
		},
	).AsStrSlice()
	if err != nil {
		return "", "", err
	}
	if len(evicted) >= 2 {
		keys := make([]string, 0, len(evicted))
		for i := 0; i+1 < len(evicted); i += 2 {
			if evicted[i] != "" {
				keys = append(keys, s.confirmed(evicted[i]))
			}
			if evicted[i+1] != "" {
				keys = append(keys, s.refreshKey(evicted[i+1]))
			}
		}
		if len(keys) > 0 {
			if err := s.client.Do(ctx, s.client.B().Del().Key(keys...).Build()).Error(); err != nil {
				return "", "", err
			}
		}
	}
	return token, meta.ID, nil
}

// verifySession combines HGET + JSON version/expiry validation + EXISTS on the
// refresh key into a single Valkey round-trip.
//
// KEYS: user's sessions hash.
// ARGV: session_id, refresh_key_prefix, now_unix, check_version ("0"|"1"),
// live_version, has_claim_version ("0"|"1"), claim_version, allow_kept ("0"|"1").
var verifySession = valkey.NewLuaScript(`
local raw = redis.call('HGET', KEYS[1], ARGV[1])
if not raw then return 0 end
local ok, meta = pcall(cjson.decode, raw)
if not ok or type(meta) ~= 'table' then return 0 end
if ARGV[4] == '1' then
  local live = tonumber(ARGV[5])
  if tonumber(meta.version) ~= live then return 0 end
  if ARGV[6] == '1' then
    local claim = tonumber(ARGV[7])
    if claim ~= live then
      if ARGV[8] ~= '1' or meta.kept_from == nil or tonumber(meta.kept_from) ~= claim then
        return 0
      end
    end
  end
end
local now = tonumber(ARGV[3])
if meta.expires_at and tonumber(meta.expires_at) > 0 and now >= tonumber(meta.expires_at) then
  return 0
end
if not meta.refresh or meta.refresh == '' then return 0 end
return redis.call('EXISTS', ARGV[2] .. meta.refresh)
`)

// Active reports whether sessionID currently belongs to a live, non-expired
// session of userID.
func (s *Sessions) Active(ctx context.Context, userID uuid.UUID, sessionID string) (bool, error) {
	if sessionID == "" {
		return false, nil
	}
	alive, err := verifySession.Exec(ctx, s.client,
		[]string{s.sessionsKey(userID)},
		[]string{sessionID, s.refreshKey(""), strconv.FormatInt(time.Now().Unix(), 10), "0", "0", "0", "0", "0"},
	).AsInt64()
	return alive > 0, err
}

// Verify reports whether sessionID is a live, non-expired session of userID
// stamped at liveVersion. When claimVersion is non-nil it must match
// liveVersion (or kept_from on a session explicitly preserved by Keep across a
// self-password-change when allowKept is true).
func (s *Sessions) Verify(ctx context.Context, userID uuid.UUID, sessionID string, liveVersion int64, claimVersion *int64, allowKept bool) (bool, error) {
	if sessionID == "" {
		return false, nil
	}
	hasClaim, claimStr := "0", "0"
	if claimVersion != nil {
		hasClaim = "1"
		claimStr = strconv.FormatInt(*claimVersion, 10)
	}
	allowKeptStr := "0"
	if allowKept {
		allowKeptStr = "1"
	}
	alive, err := verifySession.Exec(ctx, s.client,
		[]string{s.sessionsKey(userID)},
		[]string{
			sessionID, s.refreshKey(""), strconv.FormatInt(time.Now().Unix(), 10),
			"1", strconv.FormatInt(liveVersion, 10), hasClaim, claimStr, allowKeptStr,
		},
	).AsInt64()
	return alive > 0, err
}

// Lookup finds the session of a refresh token, rotated or not.
func (s *Sessions) Lookup(ctx context.Context, token string) (uuid.UUID, string, bool, error) {
	g, ok, err := s.grant(ctx, token)
	if !ok || err != nil {
		return uuid.Nil, "", false, err
	}
	meta, err := s.get(ctx, g.user, g.Session)
	return g.user, g.Session, meta != nil, err
}

// Rotated is what trading a refresh token gave.
type Rotated struct {
	User    uuid.UUID
	Session string
	Refresh string
	// The account's credentials version the session was made at.
	Version int64
	// Who acts as the account in the session, if someone does.
	Impersonator *security.Actor
}

// Rotate trades a refresh token for its successor, for ttl. It returns false
// when the token or its session is not valid.
func (s *Sessions) Rotate(ctx context.Context, token string, ttl time.Duration) (Rotated, bool, error) {
	g, ok, err := s.grant(ctx, token)
	if !ok || err != nil {
		return Rotated{}, false, err
	}
	meta, err := s.get(ctx, g.user, g.Session)
	if meta == nil || err != nil {
		return Rotated{}, false, err
	}
	// An impersonation ends when it does, however often it is refreshed.
	if meta.Impersonator != nil {
		ttl = min(ttl, time.Until(time.Unix(meta.Impersonator.Until, 0)))
		if ttl < time.Second {
			return Rotated{}, false, nil
		}
	}
	now := time.Now().UTC()
	seconds := max(int64(1), int64(ttl.Seconds()))
	next := s.signer.Derive("refresh", token)
	digest := hex.EncodeToString(security.Digest(next))
	nextSealed := base64.RawURLEncoding.EncodeToString(s.signer.Seal([]byte(next)))
	raw, err := rotate.Exec(ctx, s.client,
		[]string{s.refreshKey(hex.EncodeToString(security.Digest(token))), s.refreshKey(digest), s.sessionsKey(g.user)},
		[]string{
			strconv.Itoa(int(rotationGrace.Seconds())), strconv.FormatInt(seconds, 10), digest,
			api.ClientIP(ctx), text.Clip(api.UserAgent(ctx), 256), now.Format(time.RFC3339Nano),
			nextSealed, strconv.FormatInt(now.Unix(), 10), strconv.FormatInt(now.Unix()+seconds, 10),
		}).ToString()
	if valkey.IsValkeyNil(err) {
		return Rotated{}, false, nil
	}
	if err != nil {
		return Rotated{}, false, err
	}
	var returned grant
	if err := json.Unmarshal([]byte(raw), &returned); err != nil {
		return Rotated{}, false, err
	}
	if returned.Rotated && returned.Next != "" {
		sealed, err := base64.RawURLEncoding.DecodeString(returned.Next)
		if err != nil {
			return Rotated{}, false, err
		}
		opened, err := s.signer.Open(sealed)
		if err != nil {
			return Rotated{}, false, err
		}
		next = string(opened)
	}
	return Rotated{User: g.user, Session: g.Session, Refresh: next, Version: meta.Version, Impersonator: meta.Impersonator}, true, nil
}

// restamp moves a session to a credentials version, if it is still there,
// remembering its previous version so its current access token stays valid
// until rotated while all other sessions end immediately.
//
// KEYS: the user's sessions. ARGV: the session, the version.
var restamp = valkey.NewLuaScript(`
local raw = redis.call('HGET', KEYS[1], ARGV[1])
if not raw then return 0 end
local meta = cjson.decode(raw)
local next_ver = tonumber(ARGV[2])
if meta.version ~= next_ver then
  meta.kept_from = meta.version
  meta.version = next_ver
end
redis.call('HSET', KEYS[1], ARGV[1], cjson.encode(meta))
return 1
`)

// Keep moves a session to the account's new credentials version, e.g. the
// one that changed the password, which goes on while the others end.
func (s *Sessions) Keep(ctx context.Context, user uuid.UUID, session string, version int64) error {
	return restamp.Exec(ctx, s.client, []string{s.sessionsKey(user)},
		[]string{session, strconv.FormatInt(version, 10)}).Error()
}

type found struct {
	grant
	user uuid.UUID
}

func (s *Sessions) grant(ctx context.Context, token string) (found, bool, error) {
	digest := hex.EncodeToString(security.Digest(token))
	raw, err := s.client.Do(ctx, s.client.B().Get().Key(s.refreshKey(digest)).Build()).ToString()
	if valkey.IsValkeyNil(err) {
		return found{}, false, nil
	}
	if err != nil {
		return found{}, false, err
	}
	var g found
	if err := json.Unmarshal([]byte(raw), &g.grant); err != nil {
		return found{}, false, err
	}
	g.user, err = uuid.Parse(g.User)
	return g, err == nil, err
}

func (s *Sessions) get(ctx context.Context, user uuid.UUID, session string) (*stored, error) {
	raw, err := s.client.Do(ctx, s.client.B().Hget().Key(s.sessionsKey(user)).Field(session).Build()).ToString()
	if valkey.IsValkeyNil(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var meta stored
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		return nil, err
	}
	return &meta, nil
}

// List returns the live sessions of a user, most recent first, and forgets
// those whose refresh token expired.
func (s *Sessions) List(ctx context.Context, user uuid.UUID, current string) ([]Session, error) {
	all, err := s.client.Do(ctx, s.client.B().Hgetall().Key(s.sessionsKey(user)).Build()).AsStrMap()
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return []Session{}, nil
	}
	type item struct {
		id   string
		meta stored
	}
	items := make([]item, 0, len(all))
	cmds := make([]valkey.Completed, 0, len(all))
	for id, raw := range all {
		var meta stored
		if err := json.Unmarshal([]byte(raw), &meta); err != nil {
			return nil, err
		}
		items = append(items, item{id: id, meta: meta})
		cmds = append(cmds, s.client.B().Exists().Key(s.refreshKey(meta.Refresh)).Build())
	}
	results := s.client.DoMulti(ctx, cmds...)
	out := make([]Session, 0, len(items))
	var dead []string
	for i, res := range results {
		alive, err := res.AsInt64()
		if err != nil {
			return nil, err
		}
		if alive == 0 {
			dead = append(dead, items[i].id)
			continue
		}
		meta := items[i].meta
		meta.Current = items[i].id == current
		out = append(out, meta.Session)
	}
	if len(dead) > 0 {
		if err := s.client.Do(ctx, s.client.B().Hdel().Key(s.sessionsKey(user)).Field(dead...).Build()).Error(); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(out, func(a, b Session) int { return b.SeenAt.Compare(a.SeenAt) })
	return out, nil
}

// Revoke ends one session and clears its step-up confirmation; it reports
// whether there was a live session entry.
func (s *Sessions) Revoke(ctx context.Context, user uuid.UUID, session string) (bool, error) {
	if session == "" {
		return false, nil
	}
	meta, err := s.get(ctx, user, session)
	if err != nil {
		return false, err
	}
	c := s.client
	if meta == nil {
		if err := c.Do(ctx, c.B().Del().Key(s.confirmed(session)).Build()).Error(); err != nil {
			return false, err
		}
		return false, nil
	}
	delKeys := []string{s.confirmed(session)}
	if meta.Refresh != "" {
		delKeys = append(delKeys, s.refreshKey(meta.Refresh))
	}
	for _, r := range c.DoMulti(ctx,
		c.B().Del().Key(delKeys...).Build(),
		c.B().Hdel().Key(s.sessionsKey(user)).Field(session).Build(),
	) {
		if r.Error() != nil {
			return false, r.Error()
		}
	}
	return true, nil
}

// RevokeAll ends every session of a user but keep, e.g. after a password change,
// deleting each revoked session's refresh token and step-up confirmation key.
func (s *Sessions) RevokeAll(ctx context.Context, user uuid.UUID, keep string) error {
	all, err := s.client.Do(ctx, s.client.B().Hgetall().Key(s.sessionsKey(user)).Build()).AsStrMap()
	if err != nil || len(all) == 0 {
		return err
	}
	delKeys := make([]string, 0, len(all)*2)
	delFields := make([]string, 0, len(all))
	for id, raw := range all {
		if id == keep {
			continue
		}
		delFields = append(delFields, id)
		delKeys = append(delKeys, s.confirmed(id))
		var meta stored
		if err := json.Unmarshal([]byte(raw), &meta); err == nil && meta.Refresh != "" {
			delKeys = append(delKeys, s.refreshKey(meta.Refresh))
		}
	}
	if len(delFields) == 0 {
		return nil
	}
	c := s.client
	cmds := []valkey.Completed{
		c.B().Del().Key(delKeys...).Build(),
		c.B().Hdel().Key(s.sessionsKey(user)).Field(delFields...).Build(),
	}
	for _, r := range c.DoMulti(ctx, cmds...) {
		if r.Error() != nil {
			return r.Error()
		}
	}
	return nil
}

// ConfirmedFor is how long a session counts as its account having just
// proved again who it is, for what asks that, e.g. making an API token.
const ConfirmedFor = 10 * time.Minute

func (s *Sessions) confirmed(session string) string {
	return s.bus.Key("sessions", "confirmed", session)
}

// Confirm records that the account of a session proved again who it is.
func (s *Sessions) Confirm(ctx context.Context, session string) (time.Time, error) {
	until := time.Now().Add(ConfirmedFor)
	err := s.client.Do(ctx, s.client.B().Set().Key(s.confirmed(session)).Value(strconv.FormatInt(until.Unix(), 10)).
		Ex(ConfirmedFor).Build()).Error()
	return until, err
}

// ConfirmedUntil is until when a session counts as confirmed; zero when it does not.
func (s *Sessions) ConfirmedUntil(ctx context.Context, session string) (time.Time, error) {
	if session == "" {
		return time.Time{}, nil
	}
	until, err := s.client.Do(ctx, s.client.B().Get().Key(s.confirmed(session)).Build()).AsInt64()
	if valkey.IsValkeyNil(err) {
		return time.Time{}, nil
	}
	return time.Unix(until, 0), err
}

// Confirmed fails unless the actor signed in through a live session whose
// account proved again who it is within ConfirmedFor: what an API token
// or a stolen session could not do then is make another way in.
func (u *Users) Confirmed(ctx context.Context, actor *authz.Principal) error {
	if actor.Impersonator != nil {
		return apierr.Forbidden("impersonating", "only %s may do this, not someone acting as them", actor.Username)
	}
	if actor.Session == "" {
		return apierr.Forbidden("reauth_required", "sign in to do this; an API token cannot")
	}
	sessions := u.Sessions()
	active, err := sessions.Active(ctx, actor.ID, actor.Session)
	if err != nil {
		return err
	}
	if !active {
		return apierr.Unauthorized("invalid_token", "invalid or expired token")
	}
	until, err := sessions.ConfirmedUntil(ctx, actor.Session)
	if err == nil && !until.After(time.Now()) {
		err = apierr.Forbidden("reauth_required", "confirm who you are first")
	}
	return err
}
