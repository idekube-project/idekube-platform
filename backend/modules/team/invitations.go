package team

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/modules/team/store"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	userstore "github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

// A team's admins invite people to join it: an account they find, or an
// address, which is sent a link. Nobody joins a team without saying so.

// invitationTTL is how long an invitation may be accepted.
const invitationTTL = 7 * 24 * time.Hour

type Candidate struct {
	ID          uuid.UUID `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	AvatarURL   *string   `json:"avatar_url"`
}

type InvitationCreate struct {
	UserID *uuid.UUID `json:"user_id,omitempty" required:"false" doc:"An account to invite; or else email."`
	Email  string     `json:"email,omitempty" required:"false" format:"email" maxLength:"254" doc:"An address to send a link to join with."`
	Role   string     `json:"role" enum:"owner,admin,member,viewer"`
}

// InvitationOut is an invitation as the team's admins see it.
type InvitationOut struct {
	ID        uuid.UUID  `json:"id"`
	UserID    *uuid.UUID `json:"user_id"`
	Username  string     `json:"username" doc:"Of the account invited; empty for an address."`
	Email     *string    `json:"email" doc:"The address invited, for an invitation by link."`
	Role      string     `json:"role"`
	Inviter   string     `json:"inviter"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
}

// Invited is an invitation as whom it is for sees it.
type Invited struct {
	ID        uuid.UUID `json:"id"`
	TeamID    uuid.UUID `json:"team_id"`
	TeamName  string    `json:"team_name"`
	Role      string    `json:"role"`
	Inviter   string    `json:"inviter"`
	ExpiresAt time.Time `json:"expires_at"`
}

type InvitationToken struct {
	Token string `json:"token" minLength:"1" maxLength:"128" doc:"From the link sent to the address invited."`
}

type InvitationPath struct {
	InvitationID uuid.UUID `path:"invitation_id"`
}

func (t *Teams) invite(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID, in InvitationCreate) (InvitationOut, error) {
	team, err := t.manageMembers(ctx, tx, actor, id, in.Role)
	if err != nil {
		return InvitationOut{}, err
	}
	made := store.CreateInvitationParams{
		TeamID: team.ID, Role: in.Role, InvitedBy: &actor.ID, ExpiresAt: time.Now().Add(invitationTTL),
	}
	detail := map[string]any{"name": team.Name, "role": in.Role, "inviter": actor.Username}
	whom := ""
	switch {
	case in.UserID != nil && in.Email == "":
		invitee, err := user.Get(ctx, tx, *in.UserID, false)
		if apierr.IsNotFound(err) || err == nil && invitee.Status != "active" {
			return InvitationOut{}, apierr.NotFound("not_found", "no such account")
		}
		if err != nil {
			return InvitationOut{}, err
		}
		if level, err := LevelIn(ctx, tx, team.ID, invitee.ID); err != nil || level != None {
			if err == nil {
				err = apierr.Conflict("already_member", "'%s' is already a member", invitee.Username)
			}
			return InvitationOut{}, err
		}
		made.UserID, whom = &invitee.ID, invitee.Username
		detail["user"] = invitee.ID.String()
	case in.UserID == nil && in.Email != "":
		if !t.d.Notices.Mailed(invitedKind) {
			return InvitationOut{}, apierr.New(http.StatusUnprocessableEntity, "invite_by_email_off",
				"invitations are not sent by email here: invite an account instead")
		}
		token := security.Token(32)
		email := strings.TrimSpace(in.Email)
		made.Email, made.TokenHash, whom = &email, security.Digest(token), email
		inviter, err := user.Get(ctx, tx, actor.ID, false)
		if err != nil {
			return InvitationOut{}, err
		}
		detail["address"] = email
		detail["token_sealed"] = base64.StdEncoding.EncodeToString(t.d.Signer.Seal([]byte(token)))
		detail["locale"] = inviter.Locale
	default:
		return InvitationOut{}, apierr.Invalid("invite either an account or an address")
	}
	q := store.New(tx)
	// One expired is no longer in the way.
	if err := q.DropExpiredInvitations(ctx, team.ID); err != nil {
		return InvitationOut{}, err
	}
	invitation, err := q.CreateInvitation(ctx, made)
	if db.IsNotFound(err) {
		return InvitationOut{}, apierr.Conflict("already_invited", "'%s' is invited already", whom)
	}
	if err != nil {
		return InvitationOut{}, err
	}
	if err := t.d.Audit.Record(audit.WithTeam(ctx, team.ID), tx, actor, "team.invite", team.ID.String(),
		audit.Detail{"name": team.Name, "whom": whom, "role": in.Role}); err != nil {
		return InvitationOut{}, err
	}
	if err := t.d.Events.Publish(ctx, tx, events.Event{
		ID: "team.invited:" + invitation.ID.String(), Type: "team.invited", Target: team.ID.String(), Detail: detail,
	}); err != nil {
		return InvitationOut{}, err
	}
	return InvitationOut{
		ID: invitation.ID, UserID: invitation.UserID, Username: whomName(invitation, whom), Email: invitation.Email,
		Role: invitation.Role, Inviter: actor.Username, CreatedAt: invitation.CreatedAt, ExpiresAt: invitation.ExpiresAt,
	}, nil
}

func whomName(i store.TeamInvitation, name string) string {
	if i.UserID == nil {
		return ""
	}
	return name
}

// invited tells whom an invitation is for: the account in the app and by
// email as they choose, or the address by email with the link to join.
func (t *Teams) invited(_ context.Context, _ db.DBTX, e events.Event) (*notice.Notice, error) {
	text := func(key string) string { v, _ := e.Detail[key].(string); return v }
	n := &notice.Notice{Params: map[string]string{"name": text("name"), "role": text("role"), "inviter": text("inviter")}}
	if id, err := uuid.Parse(text("user")); err == nil {
		n.To, n.Link = []uuid.UUID{id}, "/invitations"
		return n, nil
	}
	var token string
	if sealed := text("token_sealed"); sealed != "" {
		raw, err := base64.StdEncoding.DecodeString(sealed)
		if err != nil {
			return nil, apierr.Permanent(fmt.Errorf("decode sealed invitation token: %w", err))
		}
		plain, err := t.d.Signer.Open(raw)
		if err != nil {
			return nil, apierr.Permanent(fmt.Errorf("open sealed invitation token: %w", err))
		}
		token = string(plain)
	} else if legacy := text("token"); legacy != "" {
		// Rolling-upgrade fallback for invitation events queued before token sealing.
		token = legacy
	} else {
		return nil, apierr.Permanent(errors.New("invitation event missing token"))
	}
	n.Addresses, n.Locale = []string{text("address")}, text("locale")
	n.Link = "/invitations#" + token
	return n, nil
}

// invitedKind is the notice of an invitation, sent by email to an address.
const invitedKind = "team.invited"

func (t *Teams) invitationNotices() []notice.Kind {
	return []notice.Kind{
		{Name: invitedKind, Email: true, On: "team.invited", Tell: t.invited, Texts: map[string]notice.Text{
			"en": {Subject: "{inviter} invites you to the team {name}", Body: "{inviter} invites you to join the team {name} as {role}. The invitation lasts seven days."},
			"zh": {Subject: "{inviter} 邀请你加入团队 {name}", Body: "{inviter} 邀请你以 {role} 身份加入团队 {name}。邀请 7 天内有效。"},
			"fr": {Subject: "{inviter} vous invite dans l'équipe {name}", Body: "{inviter} vous invite à rejoindre l'équipe {name} en tant que {role}. L'invitation vaut sept jours."},
		}},
	}
}

// open finds an invitation still open, by id or by token.
func open(ctx context.Context, tx *db.Tx, id *uuid.UUID, token string) (store.InvitationRow, error) {
	var digest []byte
	if token != "" {
		digest = security.Digest(token)
	}
	rows, err := store.New(tx).Invitation(ctx, store.InvitationParams{ID: id, TokenHash: digest})
	if err == nil && len(rows) == 0 {
		err = apierr.NotFound("invitation_gone", "the invitation was withdrawn, used or has expired")
	}
	if err != nil {
		return store.InvitationRow{}, err
	}
	return rows[0], nil
}

// mine checks that an invitation by account is the actor's.
func mine(i store.InvitationRow, actor *authz.Principal) error {
	if i.UserID == nil || *i.UserID != actor.ID {
		return apierr.NotFound("invitation_gone", "the invitation was withdrawn, used or has expired")
	}
	return nil
}

// accept has the actor join the team of an invitation and spends it.
func (t *Teams) accept(ctx context.Context, tx *db.Tx, actor *authz.Principal, i store.InvitationRow) error {
	var (
		team store.Team
		err  error
	)
	u, err := user.Get(ctx, tx, actor.ID, true)
	if err != nil {
		return err
	}
	if u.Status != "active" {
		return apierr.Forbidden("account_inactive", "account is not active")
	}
	if i.Role == "owner" {
		lockIDs := []uuid.UUID{i.TeamID}
		if pID, ok, perr := personalTeamID(ctx, tx, actor.ID); perr != nil {
			return perr
		} else if ok {
			lockIDs = append(lockIDs, pID)
		}
		locked, lerr := LockAll(ctx, tx, lockIDs...)
		if lerr != nil {
			return lerr
		}
		var ok bool
		if team, ok = locked[i.TeamID]; !ok {
			return notFound()
		}
	} else {
		team, err = t.Lock(ctx, tx, i.TeamID)
		if err != nil {
			return err
		}
	}
	deleted, err := store.New(tx).DeleteInvitation(ctx, i.ID)
	if err != nil {
		return err
	}
	if deleted == 0 {
		return apierr.NotFound("invitation_gone", "invitation is no longer valid")
	}
	level, err := LevelIn(ctx, tx, team.ID, actor.ID)
	if err != nil || level != None {
		return err
	}
	if i.Role == "owner" {
		if err := t.admitOwnedTeam(ctx, tx, actor.ID, actor); err != nil {
			return err
		}
	}
	if err := t.Join(ctx, tx, team.ID, actor.ID, i.Role); err != nil {
		return err
	}
	return t.d.Audit.Record(audit.WithTeam(ctx, team.ID), tx, actor, "team.invitation_accept", team.ID.String(),
		audit.Detail{"name": team.Name, "role": i.Role})
}

func invitedOut(i store.InvitationRow) Invited {
	return Invited{ID: i.ID, TeamID: i.TeamID, TeamName: i.TeamName, Role: i.Role, Inviter: i.Inviter, ExpiresAt: i.ExpiresAt}
}

func (t *Teams) pruneInvitations(ctx context.Context, job *jobs.Job) error {
	q := store.New(t.d.Pool)
	var total int64
	for {
		n, err := q.PruneInvitations(ctx, pruneBatch)
		total += n
		if job != nil {
			job.Result = map[string]int64{"pruned": total}
		}
		if err != nil || n < pruneBatch {
			return err
		}
	}
}

func (t *Teams) invitationRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "teams") }

	candidates := op(http.MethodGet, "/v1/teams/{team_id}/candidates", "list_team_candidates")
	candidates.Description = "Accounts the team's admins may invite, found by the start of their username, their display name or their whole email address."
	api.Register(a, candidates, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			TeamPath
			Q string `query:"q" minLength:"1" maxLength:"254"`
		},
		) (*api.Body[[]Candidate], error) {
			if _, _, err := visible(ctx, r.Tx, r.Actor, in.TeamID, Admin); err != nil {
				return nil, err
			}
			rows, err := store.New(r.Tx).Candidates(ctx, store.CandidatesParams{TeamID: in.TeamID, Q: in.Q})
			out := make([]Candidate, len(rows))
			for i, row := range rows {
				out[i] = Candidate{
					ID: row.ID, Username: row.Username, DisplayName: row.DisplayName,
					AvatarURL: user.AvatarURL(t.d.Settings, userstore.User{ID: row.ID, AvatarVersion: row.AvatarVersion}),
				}
			}
			return api.Reply(out), err
		})

	api.Register(a, op(http.MethodGet, "/v1/teams/{team_id}/invitations", "list_team_invitations"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *TeamPath) (*api.Body[[]InvitationOut], error) {
			if _, _, err := visible(ctx, r.Tx, r.Actor, in.TeamID, Admin); err != nil {
				return nil, err
			}
			rows, err := store.New(r.Tx).TeamInvitations(ctx, in.TeamID)
			out := make([]InvitationOut, len(rows))
			for i, row := range rows {
				out[i] = InvitationOut{
					ID: row.ID, UserID: row.UserID, Username: row.Username, Email: row.Email, Role: row.Role,
					Inviter: row.Inviter, CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt,
				}
			}
			return api.Reply(out), err
		})

	api.Register(a, api.Created(op(http.MethodPost, "/v1/teams/{team_id}/invitations", "invite_to_team")), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			TeamPath
			Body InvitationCreate
		},
		) (*api.Body[InvitationOut], error) {
			made, err := t.invite(ctx, r.Tx, r.Actor, in.TeamID, in.Body)
			return api.Reply(made), err
		})

	api.Register(a, op(http.MethodDelete, "/v1/teams/{team_id}/invitations/{invitation_id}", "withdraw_team_invitation"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			TeamPath
			InvitationPath
		},
		) (*struct{}, error) {
			if _, _, err := visible(ctx, r.Tx, r.Actor, in.TeamID, Admin); err != nil {
				return nil, err
			}
			team, err := t.Lock(ctx, r.Tx, in.TeamID)
			if err != nil {
				return nil, err
			}
			if _, _, err := visible(ctx, r.Tx, r.Actor, in.TeamID, Admin); err != nil {
				return nil, err
			}
			found, err := open(ctx, r.Tx, &in.InvitationID, "")
			if err == nil && found.TeamID != in.TeamID {
				err = apierr.NotFound("invitation_gone", "the invitation was withdrawn, used or has expired")
			}
			if err != nil {
				return nil, err
			}
			deleted, err := store.New(r.Tx).DeleteInvitation(ctx, found.ID)
			if err != nil {
				return nil, err
			}
			if deleted == 0 {
				return nil, apierr.NotFound("invitation_gone", "the invitation was withdrawn, used or has expired")
			}
			return nil, t.d.Audit.Record(audit.WithTeam(ctx, team.ID), r.Tx, r.Actor, "team.invitation_withdraw", team.ID.String(),
				audit.Detail{"name": team.Name})
		})

	api.Register(a, op(http.MethodGet, "/v1/invitations", "list_my_invitations"), api.Authenticated,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]Invited], error) {
			rows, err := store.New(r.Tx).MyInvitations(ctx, &r.Actor.ID)
			out := make([]Invited, len(rows))
			for i, row := range rows {
				out[i] = invitedOut(store.InvitationRow(row))
			}
			return api.Reply(out), err
		})

	find := op(http.MethodPost, "/v1/invitations/find", "find_invitation")
	find.Description = "What the link sent to an address invites to, before accepting it."
	api.Register(a, find, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct{ Body InvitationToken }) (*api.Body[Invited], error) {
			found, err := open(ctx, r.Tx, nil, in.Body.Token)
			return api.Reply(invitedOut(found)), err
		})

	api.Register(a, op(http.MethodPost, "/v1/invitations/accept", "accept_invitation_link"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct{ Body InvitationToken }) (*api.Body[Invited], error) {
			found, err := open(ctx, r.Tx, nil, in.Body.Token)
			if err != nil {
				return nil, err
			}
			return api.Reply(invitedOut(found)), t.accept(ctx, r.Tx, r.Actor, found)
		})

	api.Register(a, op(http.MethodPost, "/v1/invitations/{invitation_id}/accept", "accept_invitation"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *InvitationPath) (*api.Body[Invited], error) {
			found, err := open(ctx, r.Tx, &in.InvitationID, "")
			if err == nil {
				err = mine(found, r.Actor)
			}
			if err != nil {
				return nil, err
			}
			return api.Reply(invitedOut(found)), t.accept(ctx, r.Tx, r.Actor, found)
		})

	api.Register(a, op(http.MethodDelete, "/v1/invitations/{invitation_id}", "decline_invitation"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *InvitationPath) (*struct{}, error) {
			found, err := open(ctx, r.Tx, &in.InvitationID, "")
			if err == nil {
				err = mine(found, r.Actor)
			}
			if err != nil {
				return nil, err
			}
			deleted, err := store.New(r.Tx).DeleteInvitation(ctx, found.ID)
			if err != nil {
				return nil, err
			}
			if deleted == 0 {
				return nil, apierr.NotFound("invitation_gone", "the invitation was withdrawn, used or has expired")
			}
			return nil, t.d.Audit.Record(audit.WithTeam(ctx, found.TeamID), r.Tx, r.Actor, "team.invitation_decline", found.TeamID.String(),
				audit.Detail{"name": found.TeamName})
		})
}
