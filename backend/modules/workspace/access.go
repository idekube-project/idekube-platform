package workspace

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/valkey-io/valkey-go"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/bus"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/modules/auth"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	userstore "github.com/idekube-project/idekube-platform/backend/modules/user/store"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

var activityKey = bus.Key("activity")

// touch notes that the workspace is in use. Buffered in Valkey: this is on
// the path of every proxied request and must not write to PostgreSQL.
func (s *Workspaces) touch(ctx context.Context, id string) error {
	client := s.d.Bus.Client
	return client.Do(ctx, client.B().Hset().Key(activityKey).FieldValue().
		FieldValue(id, strconv.FormatInt(time.Now().Unix(), 10)).Build()).Error()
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
	if Section.Get().Domain == "" {
		// Nothing can reach a workspace, so nothing would record activity.
		return nil
	}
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

type accessInput struct {
	OriginalURL string `header:"X-Original-URL"`
	Cookie      string `cookie:"idekube_ws"`
}

type accessOutput struct {
	SetCookie *http.Cookie `header:"Set-Cookie"`
}

// authorize decides whether a request to a workspace may pass; the ingress
// calls it. The first request carries a ticket in its query string, which is
// traded for a session cookie scoped to that workspace's host.
func (s *Workspaces) authorize(ctx context.Context, r *api.Request, in *accessInput) (*accessOutput, error) {
	original, err := url.Parse(in.OriginalURL)
	if err != nil {
		original = &url.URL{}
	}
	id, _, _ := strings.Cut(original.Hostname(), ".")
	audience := SessionAudience(id)
	ticket := original.Query().Get(worker.TicketParam)
	token := ticket
	if token == "" {
		token = in.Cookie
	}
	if token == "" {
		return nil, apierr.Unauthorized("unauthorized", "no workspace session")
	}
	subject, err := s.d.Signer.Decode(audience, token)
	if err != nil {
		return nil, err
	}
	denied := apierr.Unauthorized("unauthorized", "no access to this workspace")
	userID, err := uuid.Parse(subject)
	if err != nil {
		return nil, denied
	}
	account, err := userstore.New(r.Tx).GetUser(ctx, userID)
	if db.IsNotFound(err) {
		return nil, denied
	}
	if err != nil {
		return nil, err
	}
	ws, err := store.New(r.Tx).GetWorkspace(ctx, id)
	if db.IsNotFound(err) {
		return nil, denied
	}
	if err != nil {
		return nil, err
	}
	if account.Status != "active" || ws.Workspace.DeletedAt != nil {
		return nil, denied
	}
	principal, err := user.Principal(ctx, r.Tx, account)
	if err != nil {
		return nil, err
	}
	err = team.Authorize(ctx, r.Tx, principal, ws.Workspace.TeamID, ws.Workspace.CreatedBy, true, override)
	if _, ok := errors.AsType[*apierr.Error](err); ok {
		return nil, denied
	}
	if err != nil {
		return nil, err
	}
	if err := s.touch(ctx, id); err != nil {
		return nil, err
	}
	if ticket == "" {
		return &accessOutput{}, nil
	}
	ttl := auth.Section.Get().WorkspaceSessionTTLS
	return &accessOutput{SetCookie: &http.Cookie{
		Name:     worker.SessionCookie,
		Value:    s.d.Signer.Encode(audience, account.ID.String(), time.Duration(ttl)*time.Second),
		MaxAge:   ttl,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   original.Scheme == "https",
	}}, nil
}

func (s *Workspaces) accessRoutes(a *api.API) {
	op := api.Hidden(api.Operation(http.MethodGet, "/v1/auth/workspace", "authorize_workspace", "auth"))
	op.DefaultStatus = http.StatusOK
	api.Register(a, op, api.Public, s.authorize)
}
