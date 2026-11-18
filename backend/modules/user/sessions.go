package user

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/valkey-io/valkey-go"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/security"
)

// A session is one sign-in: a browser or a device. It lives in Valkey as
//
//	refresh:<digest of the refresh token>  {user, session}, expiring with the token
//	sessions:<user>                        hash of session -> Session
//
// and rotating the refresh token keeps the session. Revoking a session
// deletes both; an access token already issued stays valid until it expires.

type Session struct {
	ID        string    `json:"id"`
	Method    string    `json:"method"`
	IP        string    `json:"ip"`
	UserAgent string    `json:"user_agent"`
	CreatedAt time.Time `json:"created_at"`
	SeenAt    time.Time `json:"seen_at"`
	// Whether the request was made with this session.
	Current bool `json:"current" doc:"Whether the request was made with this session."`
}

type stored struct {
	Session
	Refresh string `json:"refresh"`
}

type grant struct {
	User    string `json:"user"`
	Session string `json:"session"`
}

func refreshKey(digest string) string   { return bus.Key("refresh", digest) }
func sessionsKey(user uuid.UUID) string { return bus.Key("sessions", user.String()) }

// Sessions issues and revokes sign-in sessions.
type Sessions struct {
	client valkey.Client
}

func NewSessions(client valkey.Client) *Sessions {
	return &Sessions{client: client}
}

// Issue stores a new refresh token for a session; an empty session starts one.
func (s *Sessions) Issue(ctx context.Context, user uuid.UUID, session, method string, ttl time.Duration) (string, string, error) {
	now := time.Now().UTC()
	meta := stored{Session: Session{ID: session, Method: method, CreatedAt: now}}
	if session == "" {
		meta.ID = security.Token(12)
	} else if previous, err := s.get(ctx, user, session); err != nil {
		return "", "", err
	} else if previous != nil {
		meta.Method, meta.CreatedAt = previous.Method, previous.CreatedAt
	}
	meta.SeenAt, meta.IP, meta.UserAgent = now, api.ClientIP(ctx), truncate(api.UserAgent(ctx), 256)
	token := security.Token(32)
	meta.Refresh = hex.EncodeToString(security.Digest(token))
	value, _ := json.Marshal(grant{User: user.String(), Session: meta.ID})
	raw, _ := json.Marshal(meta)
	c := s.client
	seconds := int64(ttl.Seconds())
	for _, err := range c.DoMulti(ctx,
		c.B().Set().Key(refreshKey(meta.Refresh)).Value(string(value)).ExSeconds(seconds).Build(),
		c.B().Hset().Key(sessionsKey(user)).FieldValue().FieldValue(meta.ID, string(raw)).Build(),
		c.B().Expire().Key(sessionsKey(user)).Seconds(seconds).Build(),
	) {
		if err.Error() != nil {
			return "", "", err.Error()
		}
	}
	return token, meta.ID, nil
}

// Redeem consumes a refresh token; GETDEL makes it single-use even when two
// requests race for it. It returns false when the token is not valid.
func (s *Sessions) Redeem(ctx context.Context, token string) (uuid.UUID, string, bool, error) {
	digest := hex.EncodeToString(security.Digest(token))
	raw, err := s.client.Do(ctx, s.client.B().Getdel().Key(refreshKey(digest)).Build()).ToString()
	if valkey.IsValkeyNil(err) {
		return uuid.Nil, "", false, nil
	}
	if err != nil {
		return uuid.Nil, "", false, err
	}
	var g grant
	if err := json.Unmarshal([]byte(raw), &g); err != nil {
		return uuid.Nil, "", false, err
	}
	user, err := uuid.Parse(g.User)
	if err != nil {
		return uuid.Nil, "", false, err
	}
	meta, err := s.get(ctx, user, g.Session)
	if err != nil || meta == nil {
		return uuid.Nil, "", false, err
	}
	return user, g.Session, true, nil
}

func (s *Sessions) get(ctx context.Context, user uuid.UUID, session string) (*stored, error) {
	raw, err := s.client.Do(ctx, s.client.B().Hget().Key(sessionsKey(user)).Field(session).Build()).ToString()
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
	all, err := s.client.Do(ctx, s.client.B().Hgetall().Key(sessionsKey(user)).Build()).AsStrMap()
	if err != nil {
		return nil, err
	}
	out := []Session{}
	for id, raw := range all {
		var meta stored
		if err := json.Unmarshal([]byte(raw), &meta); err != nil {
			return nil, err
		}
		alive, err := s.client.Do(ctx, s.client.B().Exists().Key(refreshKey(meta.Refresh)).Build()).AsInt64()
		if err != nil {
			return nil, err
		}
		if alive == 0 {
			if err := s.client.Do(ctx, s.client.B().Hdel().Key(sessionsKey(user)).Field(id).Build()).Error(); err != nil {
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
		c.B().Del().Key(refreshKey(meta.Refresh)).Build(),
		c.B().Hdel().Key(sessionsKey(user)).Field(session).Build(),
	) {
		if err.Error() != nil {
			return false, err.Error()
		}
	}
	return true, nil
}

// RevokeAll ends every session of a user but keep, e.g. after a password change.
func (s *Sessions) RevokeAll(ctx context.Context, user uuid.UUID, keep string) error {
	ids, err := s.client.Do(ctx, s.client.B().Hkeys().Key(sessionsKey(user)).Build()).AsStrSlice()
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

func truncate(s string, n int) string {
	if runes := []rune(s); len(runes) > n {
		return string(runes[:n])
	}
	return strings.ToValidUTF8(s, "")
}
