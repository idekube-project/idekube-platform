package canvas

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/plugins/canvas/store"
)

// People connect who they are on an LMS to their account themselves, signed
// in to the platform, the first time they open it from the LMS: a launch
// names someone the LMS vouches for, never an account, and signs no one in.

type LaunchOut struct {
	Platform string `json:"platform" doc:"The LMS the launch came from."`
	Person   string `json:"person" doc:"Who the LMS says opened it."`
	Email    string `json:"email"`
	Course   string `json:"course"`
	// Whom the person is connected to: the caller, another account or none.
	Connected string     `json:"connected" enum:"you,another,none" doc:"Whom the person is connected to: the caller, another account, or no one yet."`
	Placing   bool       `json:"placing" doc:"Whether the launch places an activity, which goes on in the LMS's frame."`
	Activity  *uuid.UUID `json:"activity" doc:"The activity it opens, once the caller is connected."`
}

type ConnectionOut struct {
	PlatformID  uuid.UUID `json:"platform_id"`
	Platform    string    `json:"platform"`
	BaseURL     string    `json:"base_url"`
	Subject     string    `json:"subject"`
	Name        string    `json:"name"`
	Email       string    `json:"email"`
	ConnectedAt time.Time `json:"connected_at"`
}

// launchFor is a launch as the caller sees it.
func (c *Canvas) launchFor(ctx context.Context, tx *db.Tx, caller uuid.UUID, id string) (Launch, store.CanvasPlatform, LaunchOut, error) {
	l, p, err := c.launchOf(ctx, tx, id)
	if err != nil {
		return l, p, LaunchOut{}, err
	}
	out := LaunchOut{
		Platform: p.Title, Person: cmpOr(l.Name, l.Email, l.Subject), Email: l.Email, Course: l.Course,
		Connected: string(ConnNone), Placing: l.kind() == LaunchDeepLink,
	}
	person, err := store.New(tx).PersonOf(ctx, store.PersonOfParams{PlatformID: p.ID, Subject: l.Subject})
	switch {
	case db.IsNotFound(err):
		err = nil
	case err != nil:
	case person.UserID == caller:
		out.Connected, out.Activity = string(ConnYou), l.Activity
	default:
		out.Connected = string(ConnAnother)
	}
	return l, p, out, err
}

func (c *Canvas) connectionRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "canvas") }
	readScope := api.Scoped("canvas:read", "account:read")
	writePersonal := api.Personal.WithScope("canvas:write", "account:write")

	api.Register(a, op(http.MethodGet, "/v1/canvas/launches/{id}", "get_canvas_launch"), readScope,
		func(ctx context.Context, r *api.Request, in *struct {
			ID string `path:"id"`
		},
		) (*api.Body[LaunchOut], error) {
			_, _, out, err := c.launchFor(ctx, r.Tx, r.Actor.ID, in.ID)
			return api.Reply(out), err
		})

	connect := op(http.MethodPost, "/v1/canvas/launches/{id}/connect", "connect_canvas_launch")
	connect.Description = "Connect the person a launch names to the caller and record their course participation."
	api.Register(a, connect, writePersonal,
		func(ctx context.Context, r *api.Request, in *struct {
			ID string `path:"id"`
		},
		) (*api.Body[LaunchOut], error) {
			if r.Actor.Session == "" {
				return nil, apierr.Forbidden("forbidden", "sign in to connect an LMS account; an API token cannot")
			}
			l, p, out, err := c.launchFor(ctx, r.Tx, r.Actor.ID, in.ID)
			if err != nil {
				return nil, err
			}
			if !l.CanClaim(r.Actor.ID) {
				return nil, apierr.Conflict("canvas_connected_elsewhere",
					"%s is connected to another account: sign in as it, or disconnect them there", out.Person)
			}
			switch LaunchConnection(out.Connected) {
			case ConnAnother:
				return nil, apierr.Conflict("canvas_connected_elsewhere",
					"%s is connected to another account: sign in as it, or disconnect them there", out.Person)
			case ConnNone:
				held, err := store.New(r.Tx).Connect(ctx, store.ConnectParams{
					PlatformID: p.ID, Subject: l.Subject, UserID: r.Actor.ID, Name: l.Name, Email: l.Email,
				})
				// Another account connected them in the meantime.
				if db.IsNotFound(err) || err == nil && held != r.Actor.ID {
					return nil, apierr.Conflict("canvas_connected_elsewhere",
						"%s is connected to another account: sign in as it, or disconnect them there", out.Person)
				}
				if err != nil {
					return nil, err
				}
				if err := c.d.Audit.Record(ctx, r.Tx, r.Actor, "canvas.connect", r.Actor.ID.String(),
					audit.Detail{"platform": p.Title, "person": out.Person}); err != nil {
					return nil, err
				}
				out.Connected, out.Activity = string(ConnYou), l.Activity
			}
			if err := c.admit(ctx, r.Tx, p, l, r.Actor.ID); err != nil {
				return nil, err
			}
			actorID := r.Actor.ID
			l.ClaimedBy = &actorID
			kept, _ := json.Marshal(l)
			valkeyClient := c.d.Bus.Client
			r.Tx.OnCommit(func(cctx context.Context) {
				_ = valkeyClient.Do(cctx, valkeyClient.B().Set().Key(c.launchedKey(in.ID)).Value(string(kept)).Keepttl().Build())
			})
			return api.Reply(out), nil
		})

	api.Register(a, op(http.MethodGet, "/v1/canvas/connections", "list_canvas_connections"), readScope,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]ConnectionOut], error) {
			rows, err := store.New(r.Tx).ConnectionsOf(ctx, r.Actor.ID)
			out := make([]ConnectionOut, len(rows))
			for i, row := range rows {
				out[i] = ConnectionOut{
					PlatformID: row.PlatformID, Platform: row.PlatformTitle, BaseURL: row.BaseURL, Subject: row.Subject,
					Name: row.Name, Email: row.Email, ConnectedAt: row.ConnectedAt,
				}
			}
			return api.Reply(out), err
		})

	disconnect := op(http.MethodDelete, "/v1/canvas/connections/{platform_id}/{subject}", "disconnect_canvas")
	disconnect.Description = "Disconnect a person of an LMS from the caller. The caller stays in the teams they joined."
	disconnect.DefaultStatus = http.StatusNoContent
	api.Register(a, disconnect, writePersonal,
		func(ctx context.Context, r *api.Request, in *struct {
			PlatformID uuid.UUID `path:"platform_id"`
			Subject    string    `path:"subject"`
		},
		) (*struct{}, error) {
			if r.Actor.Session == "" {
				return nil, apierr.Forbidden("forbidden", "sign in to disconnect an LMS account; an API token cannot")
			}
			q := store.New(r.Tx)
			n, err := q.Disconnect(ctx, store.DisconnectParams{UserID: r.Actor.ID, PlatformID: in.PlatformID, Subject: in.Subject})
			if err == nil && n == 0 {
				err = apierr.NotFound("not_found", "no such connection")
			}
			if err != nil {
				return nil, err
			}
			if err := q.ForgetToken(ctx, store.ForgetTokenParams{UserID: r.Actor.ID, PlatformID: in.PlatformID}); err != nil {
				return nil, err
			}
			return nil, c.d.Audit.Record(ctx, r.Tx, r.Actor, "canvas.disconnect", r.Actor.ID.String(),
				audit.Detail{"platform": in.PlatformID, "subject": in.Subject})
		})
}
