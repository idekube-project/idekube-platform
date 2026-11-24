package user

import (
	"context"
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
// A rotated token is not deleted but marked, and lives on for a minute:
// asked again, it gives the same successor, which is derived from it with
// the server's key. A client that lost the answer to a reload or to the
// network is then still signed in, and nothing secret is stored for it.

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
	Refresh string `json:"refresh"`
	Version int64  `json:"version"`
	// Who acts as the account in the session, and until when it lasts,
	// whatever the refresh tokens' lifetime.
	Impersonator *security.Actor `json:"impersonator,omitempty"`
}

type grant struct {
	User    string `json:"user"`
	Session string `json:"session"`
	Rotated bool   `json:"rotated,omitempty"`
}

const rotationGrace = time.Minute

// rotate replaces a refresh token by its successor, once: a token already
// rotated changes nothing. It answers the token's grant, or nothing when the
// token or its session is gone.
//
// KEYS: the token's grant, its successor's, the user's sessions.
// ARGV: grace and lifetime in seconds, the successor's digest, the client's
// address, user agent and time.
var rotate = valkey.NewLuaScript(`
local raw = redis.call('GET', KEYS[1])
if not raw then return false end
local grant = cjson.decode(raw)
local stored = redis.call('HGET', KEYS[3], grant.session)
if not stored then return false end
if not grant.rotated then
  redis.call('SET', KEYS[2], raw, 'EX', ARGV[2])
  grant.rotated = true
  redis.call('SET', KEYS[1], cjson.encode(grant), 'EX', ARGV[1])
  local meta = cjson.decode(stored)
  meta.refresh, meta.ip, meta.user_agent, meta.seen_at = ARGV[3], ARGV[4], ARGV[5], ARGV[6]
  redis.call('HSET', KEYS[3], grant.session, cjson.encode(meta))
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
	meta.SeenAt, meta.IP, meta.UserAgent = time.Now().UTC(), api.ClientIP(ctx), text.Clip(api.UserAgent(ctx), 256)
	token := security.Token(32)
	meta.Refresh = hex.EncodeToString(security.Digest(token))
	value, _ := json.Marshal(grant{User: user.String(), Session: meta.ID})
	raw, _ := json.Marshal(meta)
	c := s.client
	seconds := int64(ttl.Seconds())
	// The account's sessions live as long as the longest of them.
	for _, err := range c.DoMulti(ctx,
		c.B().Set().Key(s.refreshKey(meta.Refresh)).Value(string(value)).ExSeconds(seconds).Build(),
		c.B().Hset().Key(s.sessionsKey(user)).FieldValue().FieldValue(meta.ID, string(raw)).Build(),
		c.B().Expire().Key(s.sessionsKey(user)).Seconds(seconds).Nx().Build(),
		c.B().Expire().Key(s.sessionsKey(user)).Seconds(seconds).Gt().Build(),
	) {
		if err.Error() != nil {
			return "", "", err.Error()
		}
	}
	return token, meta.ID, nil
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
	next := s.signer.Derive("refresh", token)
	digest := hex.EncodeToString(security.Digest(next))
	err = rotate.Exec(ctx, s.client,
		[]string{s.refreshKey(hex.EncodeToString(security.Digest(token))), s.refreshKey(digest), s.sessionsKey(g.user)},
		[]string{
			strconv.Itoa(int(rotationGrace.Seconds())), strconv.Itoa(int(ttl.Seconds())), digest,
			api.ClientIP(ctx), text.Clip(api.UserAgent(ctx), 256), time.Now().UTC().Format(time.RFC3339Nano),
		}).Error()
	if valkey.IsValkeyNil(err) {
		return Rotated{}, false, nil
	}
	if err != nil {
		return Rotated{}, false, err
	}
	return Rotated{User: g.user, Session: g.Session, Refresh: next, Version: meta.Version, Impersonator: meta.Impersonator}, true, nil
}

// restamp moves a session to a credentials version, if it is still there.
//
// KEYS: the user's sessions. ARGV: the session, the version.
var restamp = valkey.NewLuaScript(`
local raw = redis.call('HGET', KEYS[1], ARGV[1])
if not raw then return 0 end
local meta = cjson.decode(raw)
meta.version = tonumber(ARGV[2])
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
	out := []Session{}
	for id, raw := range all {
		var meta stored
		if err := json.Unmarshal([]byte(raw), &meta); err != nil {
			return nil, err
		}
		alive, err := s.client.Do(ctx, s.client.B().Exists().Key(s.refreshKey(meta.Refresh)).Build()).AsInt64()
		if err != nil {
			return nil, err
		}
		if alive == 0 {
			if err := s.client.Do(ctx, s.client.B().Hdel().Key(s.sessionsKey(user)).Field(id).Build()).Error(); err != nil {
				return nil, err
			}
			continue
		}
		meta.Current = id == current
		out = append(out, meta.Session)
	}
	slices.SortFunc(out, func(a, b Session) int { return b.SeenAt.Compare(a.SeenAt) })
	return out, nil
}

// Revoke ends one session; it reports whether there was one.
func (s *Sessions) Revoke(ctx context.Context, user uuid.UUID, session string) (bool, error) {
	meta, err := s.get(ctx, user, session)
	if err != nil || meta == nil {
		return false, err
	}
	c := s.client
	for _, err := range c.DoMulti(ctx,
		c.B().Del().Key(s.refreshKey(meta.Refresh)).Build(),
		c.B().Hdel().Key(s.sessionsKey(user)).Field(session).Build(),
	) {
		if err.Error() != nil {
			return false, err.Error()
		}
	}
	return true, nil
}

// RevokeAll ends every session of a user but keep, e.g. after a password change.
func (s *Sessions) RevokeAll(ctx context.Context, user uuid.UUID, keep string) error {
	ids, err := s.client.Do(ctx, s.client.B().Hkeys().Key(s.sessionsKey(user)).Build()).AsStrSlice()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if id == keep {
			continue
		}
		if _, err := s.Revoke(ctx, user, id); err != nil {
			return err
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

// Confirmed fails unless the actor signed in through a session whose
// account proved again who it is within ConfirmedFor: what an API token
// or a stolen session could not do then is make another way in.
func (u *Users) Confirmed(ctx context.Context, actor *authz.Principal) error {
	if actor.Impersonator != nil {
		return apierr.Forbidden("impersonating", "only %s may do this, not someone acting as them", actor.Username)
	}
	if actor.Session == "" {
		return apierr.Forbidden("reauth_required", "sign in to do this; an API token cannot")
	}
	until, err := u.Sessions().ConfirmedUntil(ctx, actor.Session)
	if err == nil && until.IsZero() {
		err = apierr.Forbidden("reauth_required", "confirm who you are first")
	}
	return err
}
