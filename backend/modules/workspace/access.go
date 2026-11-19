package workspace

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/valkey-io/valkey-go"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/auth"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	userstore "github.com/idekube-project/idekube-platform/backend/modules/user/store"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

var activityKey = bus.Key("activity")

// touch notes that workspaces are in use. Buffered in Valkey: every worker
// reports every half a minute, which must not each write to PostgreSQL.
func (s *Workspaces) touch(ctx context.Context, ids ...string) error {
	client := s.d.Bus.Client
	now := strconv.FormatInt(time.Now().Unix(), 10)
	fields := client.B().Hset().Key(activityKey).FieldValue()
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

// SweepIdle records the buffered activity and stops workspaces that have
// been idle for longer than their timeout.
func (s *Workspaces) SweepIdle(ctx context.Context, job *jobs.Job) error {
	client := s.d.Bus.Client
	seen, err := client.Do(ctx, client.B().Hgetall().Key(activityKey).Build()).AsStrMap()
	if err != nil {
		return err
	}
	err = db.In(ctx, s.d.Pool, func(tx *db.Tx) error {
		q := store.New(tx)
		for id, at := range seen {
			seconds, err := strconv.ParseInt(at, 10, 64)
			if err != nil {
				continue
			}
			if err := q.RecordActivity(ctx, store.RecordActivityParams{Seen: seconds, ID: id}); err != nil {
				return err
			}
		}
		idle, err := q.LockIdle(ctx)
		if err != nil {
			return err
		}
		job.Result = map[string]int{"recorded": len(seen), "stopped": len(idle)}
		for _, id := range idle {
			ws, err := q.GetWorkspace(ctx, id)
			if err != nil {
				return err
			}
			if _, err := s.stop(ctx, tx, nil, ws, "idle"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || len(seen) == 0 {
		return err
	}
	args := make([]string, 0, 2*len(seen))
	for id, at := range seen {
		args = append(args, id, at)
	}
	return forget.Exec(ctx, client, []string{activityKey}, args).Error()
}

// authorize decides whether a request to a workspace may pass; the gateway
// of the workspace's worker asks. The first request carries a ticket in its
// query string, which is traded for a session cookie scoped to that
// workspace's host. Any one credential that admits the request is enough.
func (s *Workspaces) authorize(ctx context.Context, worker uuid.UUID, in *workerv1.Authorize) (*workerv1.Authorized, error) {
	denied := &workerv1.Authorized{}
	var out *workerv1.Authorized
	err := db.In(ctx, s.d.Pool, func(tx *db.Tx) error {
		ws, err := store.New(tx).GetWorkspace(ctx, in.Workspace)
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
			account, ok, err := s.admits(ctx, tx, ws, credential)
			if err != nil || !ok {
				if err != nil {
					return err
				}
				continue
			}
			out = &workerv1.Authorized{Allowed: true}
			if credential == in.Ticket {
				out.SetCookie = s.session(ws, account).String()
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
	s.authorizations.WithLabelValues(result).Inc()
	return out, err
}

// holder is whom a token of the workspace was issued to; a token that is
// forged, expired or for another workspace has none.
func (s *Workspaces) holder(ws Workspace, token string) (uuid.UUID, bool) {
	subject, err := s.d.Signer.Decode(SessionAudience(ws.Workspace.ID), token)
	if err != nil {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(subject)
	return id, err == nil
}

// admits tells whether a token is a live session of someone who may still open the workspace.
func (s *Workspaces) admits(ctx context.Context, tx *db.Tx, ws Workspace, token string) (userstore.User, bool, error) {
	userID, ok := s.holder(ws, token)
	if !ok {
		return userstore.User{}, false, nil
	}
	account, err := userstore.New(tx).GetUser(ctx, userID)
	if db.IsNotFound(err) || err == nil && account.Status != "active" {
		return account, false, nil
	}
	if err != nil {
		return account, false, err
	}
	principal, err := user.Principal(ctx, tx, account)
	if err != nil {
		return account, false, err
	}
	err = team.Authorize(ctx, tx, principal, ws.Workspace.TeamID, ws.Workspace.CreatedBy, true, override)
	if _, ok := errors.AsType[*apierr.Error](err); ok {
		return account, false, nil
	}
	return account, err == nil, err
}

// session is the cookie a ticket is traded for.
func (s *Workspaces) session(ws Workspace, account userstore.User) *http.Cookie {
	ttl := auth.Section.Of(s.d.Settings).WorkspaceSessionTTLS
	return &http.Cookie{
		Name:     worker.SessionCookie,
		Value:    s.d.Signer.Encode(SessionAudience(ws.Workspace.ID), account.ID.String(), time.Duration(ttl)*time.Second),
		MaxAge:   ttl,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   ws.Worker.Scheme == "https",
	}
}

// observed records the activity a worker's gateway saw: workspaces that
// passed enough traffic to tell a person at work from an idle browser tab.
func (s *Workspaces) observed(ctx context.Context, worker uuid.UUID, bytes map[string]uint64) error {
	threshold := uint64(Section.Of(s.d.Settings).ActivityBytes)
	var busy []string
	for id, n := range bytes {
		if n >= threshold {
			busy = append(busy, id)
		}
	}
	if len(busy) == 0 {
		return nil
	}
	ours, err := store.New(s.d.Pool).OnWorker(ctx, store.OnWorkerParams{Ids: busy, WorkerID: worker})
	if err != nil || len(ours) == 0 {
		return err
	}
	return s.touch(ctx, ours...)
}
