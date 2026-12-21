package canvas

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/objectstore"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/text"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
	"github.com/idekube-project/idekube-platform/backend/plugins/canvas/store"
)

type CourseTeamOption struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type DeepLinkOut struct {
	Course  string `json:"course"`
	BaseURL string `json:"base_url" doc:"Origin URL of the registered LMS platform."`
	// Who the LMS says is placing, and whether they connected an account.
	Person     string             `json:"person"`
	Connected  bool               `json:"connected" doc:"Whether the teacher connected an account of the platform; until then they can do nothing else."`
	Authorized bool               `json:"authorized" doc:"Whether the teacher allowed the platform to read their course files."`
	Files      bool               `json:"files" doc:"Whether the platform can read course files at all: it has a developer key for the REST API."`
	TeamID     *uuid.UUID         `json:"team_id" doc:"The shared team currently bound to the course, if any."`
	Teams      []CourseTeamOption `json:"teams" doc:"Shared teams the teacher administers and may bind to the course."`
}

type ActivityIn struct {
	Title      string     `json:"title" minLength:"1" maxLength:"200"`
	TemplateID uuid.UUID  `json:"template_id"`
	TeamID     *uuid.UUID `json:"team_id,omitempty" nullable:"true" required:"false" doc:"Shared team to bind to the course so learners may join it and share its quota; null leaves the course unbound."`
	CPUm       int32      `json:"cpu_m" minimum:"100"`
	MemoryMB   int32      `json:"memory_mb" minimum:"128"`
	Files      []File     `json:"files" maxItems:"500"`
}

type CourseTeamIn struct {
	TeamID *uuid.UUID `json:"team_id" nullable:"true" doc:"Shared team to bind to the course; null unbinds it."`
}

type ActivityWorkspaceIn struct {
	TeamID *uuid.UUID `json:"team_id,omitempty" nullable:"true" required:"false" doc:"Team to create the workspace in; defaults to the course's bound team, or the caller's personal team."`
}

type Placed struct {
	// Where to post jwt, as the form field JWT, to place the activity.
	ReturnURL string `json:"return_url" doc:"Where to post jwt, as the form field JWT, to place the activity in the LMS."`
	BaseURL   string `json:"base_url" doc:"Origin URL of the registered LMS platform."`
	JWT       string `json:"jwt"`
}

type ActivityTeam struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Personal bool      `json:"personal" doc:"Whether this is the caller's personal team."`
	Course   bool      `json:"course" doc:"Whether this is the shared team bound to the course by its teachers."`
	Member   bool      `json:"member" doc:"Whether the caller can already create workspaces in this team without joining it."`
}

type ActivityOut struct {
	ID              uuid.UUID          `json:"id"`
	Title           string             `json:"title"`
	Course          string             `json:"course"`
	CourseTeamID    *uuid.UUID         `json:"course_team_id" doc:"The shared team bound to the course, if any."`
	CourseTeamName  string             `json:"course_team_name"`
	Teams           []ActivityTeam     `json:"teams" doc:"Teams the caller may start the workspace in, including the course's bound team."`
	ManageableTeams []CourseTeamOption `json:"manageable_teams" doc:"Shared teams a teacher of the course may bind to it."`
	TemplateID      *uuid.UUID         `json:"template_id"`
	CPUm            int32              `json:"cpu_m"`
	MemoryMB        int32              `json:"memory_mb"`
	Files           []File             `json:"files"`
	// pending until the course files are taken, then ready, or failed.
	State         string     `json:"state" enum:"pending,ready,failed"`
	SyncState     string     `json:"sync_state" enum:"pending,syncing,ready,failed" doc:"State of the most recent file-sync attempt."`
	StatusMessage string     `json:"status_message"`
	SyncedAt      *time.Time `json:"synced_at"`
	// Whether the caller may change it: they teach the course.
	Teaches   bool                    `json:"teaches" doc:"Whether the caller teaches the course and may change it."`
	Workspace *workspace.WorkspaceOut `json:"workspace" doc:"The caller's workspace for it, if they have one."`
}

// launchOf is what a launch said, while it is kept.
func (c *Canvas) launchOf(ctx context.Context, q db.DBTX, id string) (Launch, store.CanvasPlatform, error) {
	client := c.d.Bus.Client
	raw, err := client.Do(ctx, client.B().Get().Key(c.launchedKey(id)).Build()).ToString()
	var l Launch
	if err != nil || json.Unmarshal([]byte(raw), &l) != nil {
		return l, store.CanvasPlatform{}, apierr.NotFound("not_found", "the launch expired; start again from the LMS")
	}
	p, err := store.New(q).GetPlatform(ctx, l.Platform)
	return l, p, err
}

// placing is a teacher placing an activity, and the account they connected,
// none until they do: the picker's link stands for them inside the LMS's
// frame, where the platform's session does not reach.
func (c *Canvas) placing(ctx context.Context, q db.DBTX, id string) (Launch, store.CanvasPlatform, *authz.Principal, error) {
	l, p, err := c.launchOf(ctx, q, id)
	if err == nil && l.kind() != LaunchDeepLink {
		err = apierr.NotFound("not_found", "the launch expired; start again from the LMS")
	}
	if err != nil {
		return l, p, nil, err
	}
	person, err := store.New(q).PersonOf(ctx, store.PersonOfParams{PlatformID: p.ID, Subject: l.Subject})
	if db.IsNotFound(err) {
		return l, p, nil, nil
	}
	if err != nil {
		return l, p, nil, err
	}
	actor, err := user.PrincipalOf(ctx, q, person.UserID)
	return l, p, actor, err
}

// placer is the account placing, which must be connected.
func (c *Canvas) placer(ctx context.Context, q db.DBTX, id string) (Launch, store.CanvasPlatform, *authz.Principal, error) {
	l, p, actor, err := c.placing(ctx, q, id)
	if err == nil && actor == nil {
		err = apierr.Conflict("canvas_not_connected", "connect your account of the platform first")
	}
	return l, p, actor, err
}

func (c *Canvas) manageableTeams(ctx context.Context, q db.DBTX, actor *authz.Principal, currentID *uuid.UUID, currentName string) ([]CourseTeamOption, error) {
	rows, err := store.New(q).ManageableTeams(ctx, store.ManageableTeamsParams{
		Actor: actor.ID, Every: actor.Can(team.Manage),
	})
	if err != nil {
		return nil, err
	}
	out := make([]CourseTeamOption, 0, len(rows)+1)
	if currentID != nil && !slices.ContainsFunc(rows, func(r store.ManageableTeamsRow) bool { return r.ID == *currentID }) {
		out = append(out, CourseTeamOption{ID: *currentID, Name: currentName})
	}
	for _, row := range rows {
		out = append(out, CourseTeamOption{ID: row.ID, Name: row.Name})
	}
	return out, nil
}

func sameTeam(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// bindCourseTeam binds or unbinds a shared team on a course, locking the team
// before writing course rows and ensuring active course teachers are admins of
// the bound team.
func (c *Canvas) bindCourseTeam(ctx context.Context, tx *db.Tx, actor *authz.Principal, platformID uuid.UUID, contextID, courseTitle string, previous, next *uuid.UUID, alwaysAudit bool) error {
	var target *uuid.UUID
	if next != nil {
		level, err := team.LevelOf(ctx, tx, actor, *next)
		if err != nil {
			return err
		}
		if level == team.None {
			return apierr.NotFound("not_found", "team not found")
		}
		if level < team.Admin {
			return apierr.Forbidden("forbidden", "your role in this team does not allow this")
		}
		locked, err := c.p.Teams.Lock(ctx, tx, *next)
		if err != nil {
			return err
		}
		if locked.PersonalUserID != nil {
			return apierr.Forbidden("personal_team", "a personal team has no other members")
		}
		if level, err = team.LevelOf(ctx, tx, actor, locked.ID); err != nil {
			return err
		} else if level < team.Admin {
			return apierr.Forbidden("forbidden", "your role in this team does not allow this")
		}
		target = &locked.ID
	}
	q := store.New(tx)
	if err := q.BindCourseTeam(ctx, store.BindCourseTeamParams{
		PlatformID: platformID, ContextID: contextID, TeamID: target,
	}); err != nil {
		return err
	}
	if target != nil {
		teachers, err := q.CourseTeachers(ctx, store.CourseTeachersParams{PlatformID: platformID, ContextID: contextID})
		if err != nil {
			return err
		}
		for _, teacherID := range teachers {
			if err := c.p.Teams.Join(ctx, tx, *target, teacherID, "admin"); err != nil {
				return err
			}
		}
	}
	if alwaysAudit || !sameTeam(previous, target) {
		recordTarget := contextID
		auditCtx := ctx
		if target != nil {
			recordTarget = target.String()
			auditCtx = audit.WithTeam(ctx, *target)
		}
		if err := c.d.Audit.Record(auditCtx, tx, actor, "canvas.course", recordTarget,
			audit.Detail{"title": courseTitle, "team": target}); err != nil {
			return err
		}
	}
	return nil
}

func (c *Canvas) activityRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "canvas") }

	api.Register(a, op(http.MethodGet, "/v1/canvas/deep-links/{id}", "get_canvas_deep_link"), api.Public,
		func(ctx context.Context, r *api.Request, in *struct {
			ID string `path:"id"`
		},
		) (*api.Body[DeepLinkOut], error) {
			l, p, actor, err := c.placing(ctx, r.Tx, in.ID)
			if err != nil {
				return nil, err
			}
			out := DeepLinkOut{
				Course: l.Course, BaseURL: p.BaseURL, Person: cmpOr(l.Name, l.Email), Connected: actor != nil,
				Files: p.APIClientID != "" && p.APIClientSecret != nil,
				Teams: []CourseTeamOption{},
			}
			if actor != nil {
				q := store.New(r.Tx)
				var currentName string
				if course, cerr := q.GetCourse(ctx, store.GetCourseParams{PlatformID: p.ID, ContextID: l.Context}); cerr == nil {
					out.TeamID, currentName = course.ActiveTeamID, course.TeamName
				} else if !db.IsNotFound(cerr) {
					return nil, cerr
				}
				teams, terr := c.manageableTeams(ctx, r.Tx, actor, out.TeamID, currentName)
				if terr != nil {
					return nil, terr
				}
				out.Teams = teams
				_, err = q.GetToken(ctx, store.GetTokenParams{UserID: actor.ID, PlatformID: p.ID})
				out.Authorized = err == nil
				if db.IsNotFound(err) {
					err = nil
				}
			}
			return api.Reply(out), err
		})

	type authorizeOut struct {
		SetCookie http.Cookie `header:"Set-Cookie"`
		Body      struct {
			URL string `json:"url" doc:"Where to open a window in which the teacher allows the platform to read their files."`
		}
	}
	api.Register(a, op(http.MethodPost, "/v1/canvas/deep-links/{id}/authorize", "authorize_canvas_files"), api.Public,
		func(ctx context.Context, _ *api.Request, in *struct {
			ID string `path:"id"`
		},
		) (*authorizeOut, error) {
			_, p, actor, err := c.placer(ctx, c.d.Pool, in.ID)
			if err != nil {
				return nil, err
			}
			address, cookie, err := c.authorization(ctx, actor.ID, p)
			if err != nil {
				return nil, err
			}
			out := &authorizeOut{SetCookie: cookie}
			out.Body.URL = address
			return out, nil
		})

	api.Register(a, op(http.MethodGet, "/v1/canvas/deep-links/{id}/templates", "list_canvas_templates"), api.Public,
		func(ctx context.Context, r *api.Request, in *struct {
			ID string `path:"id"`
		},
		) (*api.Body[[]template.TemplateOut], error) {
			_, _, actor, err := c.placer(ctx, r.Tx, in.ID)
			if err != nil {
				return nil, err
			}
			usable, err := template.UsableBy(ctx, r.Tx, actor, 100)
			return api.Reply(usable), err
		})

	api.Register(a, op(http.MethodGet, "/v1/canvas/deep-links/{id}/files", "list_canvas_files"), api.Public,
		func(ctx context.Context, _ *api.Request, in *struct {
			ID string `path:"id"`
		},
		) (*api.Body[[]File], error) {
			l, p, actor, err := c.placer(ctx, c.d.Pool, in.ID)
			if err != nil {
				return nil, err
			}
			course, err := store.New(c.d.Pool).GetCourse(ctx, store.GetCourseParams{PlatformID: p.ID, ContextID: l.Context})
			if err != nil {
				return nil, err
			}
			token, err := c.token(ctx, actor.ID, p)
			if err != nil {
				return nil, err
			}
			listed, err := c.files(ctx, p, course.APIID, token)
			if _, known := errors.AsType[*apierr.Error](err); err != nil && !known {
				err = apierr.New(http.StatusBadGateway, "lms_failed", "the LMS did not list the files: %v", err)
			}
			if err != nil {
				return nil, err
			}
			return api.Reply(listed), nil
		})

	place := op(http.MethodPost, "/v1/canvas/deep-links/{id}", "place_canvas_activity")
	place.Description = "Make an activity of the course, optionally binding a shared team to the course, and answer the LMS with a link to it, signed by the platform."
	api.Register(a, place, api.Public,
		func(ctx context.Context, r *api.Request, in *struct {
			ID   string `path:"id"`
			Body ActivityIn
		},
		) (*api.Body[Placed], error) {
			session, p, actor, err := c.placer(ctx, r.Tx, in.ID)
			if err != nil {
				return nil, err
			}
			retURL, ok := validReturnURL(p.BaseURL, session.ReturnURL)
			if !ok {
				return nil, apierr.Forbidden("lti_token", "the LMS deep-linking return URL does not match the registered LMS")
			}
			course, err := store.New(r.Tx).GetCourse(ctx, store.GetCourseParams{PlatformID: p.ID, ContextID: session.Context})
			if err != nil {
				return nil, err
			}
			if _, err := template.Usable(ctx, r.Tx, actor, in.Body.TemplateID); err != nil {
				return nil, err
			}
			keepUnchanged := sameTeam(course.ActiveTeamID, in.Body.TeamID)
			if keepUnchanged && in.Body.TeamID != nil {
				if level, lerr := team.LevelOf(ctx, r.Tx, actor, *in.Body.TeamID); lerr != nil {
					return nil, lerr
				} else if level >= team.Admin {
					keepUnchanged = false
				}
			}
			if !keepUnchanged {
				if err := c.bindCourseTeam(ctx, r.Tx, actor, p.ID, session.Context, course.Title, course.ActiveTeamID, in.Body.TeamID, false); err != nil {
					return nil, err
				}
			}
			listed, err := json.Marshal(in.Body.Files)
			if err != nil {
				return nil, err
			}
			created, err := store.New(r.Tx).CreateActivity(ctx, store.CreateActivityParams{
				PlatformID: p.ID, ContextID: session.Context, Title: in.Body.Title, TemplateID: &in.Body.TemplateID,
				CPUm: in.Body.CPUm, MemoryMB: in.Body.MemoryMB, Files: listed, CreatedBy: &actor.ID,
			})
			if err != nil {
				return nil, err
			}
			if _, err := c.d.Jobs.Enqueue(ctx, r.Tx, "canvas.snapshot", snapshotOf{Activity: created.ID}, jobs.Options{Key: snapshotJobKey(created.ID)}); err != nil {
				return nil, err
			}
			_, launch, _ := c.endpoints()
			response := jwt.MapClaims{
				"iss": p.ClientID, "aud": p.Issuer, "iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix(),
				"nonce": security.Token(16), claimMessageType: "LtiDeepLinkingResponse", claimVersion: "1.3.0",
				claimDeployment: session.Deployment,
				"https://purl.imsglobal.org/spec/lti-dl/claim/content_items": []map[string]any{{
					"type": "ltiResourceLink", "title": created.Title, "url": launch,
					"custom": map[string]string{"activity": created.ID.String()},
					"window": map[string]string{"targetName": "_blank"},
				}},
			}
			if session.Data != "" {
				response["https://purl.imsglobal.org/spec/lti-dl/claim/data"] = session.Data
			}
			signed, err := c.sign(ctx, r.Tx, response)
			if err != nil {
				return nil, err
			}
			client := c.d.Bus.Client
			r.Tx.OnCommit(func(ctx context.Context) { client.Do(ctx, client.B().Del().Key(c.launchedKey(in.ID)).Build()) })
			auditCtx := ctx
			if in.Body.TeamID != nil {
				auditCtx = audit.WithTeam(ctx, *in.Body.TeamID)
			}
			return api.Reply(Placed{ReturnURL: retURL, BaseURL: p.BaseURL, JWT: signed}), c.d.Audit.Record(auditCtx, r.Tx, actor,
				"canvas.place", created.ID.String(), audit.Detail{"title": created.Title, "course": course.Title, "team": in.Body.TeamID})
		})

	canvasRead := api.Scoped("canvas:read", "workspaces:read", "account:read", "workspace:read", "workspace:maintain", "workspace:manage", Manage)
	canvasWrite := api.Scoped("canvas:write", "workspaces:write", "workspace:manage", Manage)

	api.Register(a, op(http.MethodGet, "/v1/canvas/activities/{id}", "get_canvas_activity"), canvasRead,
		func(ctx context.Context, r *api.Request, in *struct {
			ID uuid.UUID `path:"id"`
		},
		) (*api.Body[ActivityOut], error) {
			out, _, _, _, err := c.activity(ctx, r.Tx, r.Actor, in.ID)
			return api.Reply(out), err
		})

	bindTeam := op(http.MethodPut, "/v1/canvas/activities/{id}/team", "bind_canvas_course_team")
	bindTeam.Description = "Bind, change, or unbind the shared team associated with the activity's course."
	api.Register(a, bindTeam, canvasWrite,
		func(ctx context.Context, r *api.Request, in *struct {
			ID   uuid.UUID `path:"id"`
			Body CourseTeamIn
		},
		) (*api.Body[ActivityOut], error) {
			out, aRow, course, _, err := c.activity(ctx, r.Tx, r.Actor, in.ID)
			if err != nil {
				return nil, err
			}
			if !out.Teaches {
				return nil, apierr.Forbidden("forbidden", "only the course's teachers may bind a team to it")
			}
			if err := c.bindCourseTeam(ctx, r.Tx, r.Actor, aRow.PlatformID, aRow.ContextID, course.Title, course.ActiveTeamID, in.Body.TeamID, true); err != nil {
				return nil, err
			}
			updated, _, _, _, err := c.activity(ctx, r.Tx, r.Actor, in.ID)
			return api.Reply(updated), err
		})

	api.Register(a, op(http.MethodPost, "/v1/canvas/activities/{id}/workspace", "start_canvas_activity"), canvasWrite,
		func(ctx context.Context, r *api.Request, in *struct {
			ID   uuid.UUID `path:"id"`
			Body *ActivityWorkspaceIn
		},
		) (*api.Body[ActivityOut], error) {
			out, _, course, enrolled, err := c.activity(ctx, r.Tx, r.Actor, in.ID)
			if err != nil || out.Workspace != nil {
				return api.Reply(out), err
			}
			if out.TemplateID == nil {
				return nil, apierr.Conflict("activity_template_gone", "the activity's template was deleted; ask the teacher")
			}
			published, ok, err := template.Latest(ctx, r.Tx, *out.TemplateID)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, apierr.NotFound("template_unavailable", "the template is disabled or has no published revision")
			}
			var targetTeam uuid.UUID
			switch {
			case in.Body != nil && in.Body.TeamID != nil:
				targetTeam = *in.Body.TeamID
			case course.ActiveTeamID != nil && enrolled:
				targetTeam = *course.ActiveTeamID
			default:
				targetTeam, err = team.Personal(ctx, r.Tx, r.Actor.ID)
				if err != nil {
					return nil, err
				}
			}
			if course.ActiveTeamID != nil && targetTeam == *course.ActiveTeamID && enrolled {
				locked, err := c.p.Teams.Lock(ctx, r.Tx, targetTeam)
				if err != nil {
					return nil, err
				}
				level, err := team.LevelIn(ctx, r.Tx, locked.ID, r.Actor.ID)
				if err != nil {
					return nil, err
				}
				role := "member"
				if out.Teaches {
					role = "admin"
				}
				if out.Teaches && level < team.Admin || !out.Teaches && level < team.Member {
					if err := c.p.Teams.Join(ctx, r.Tx, locked.ID, r.Actor.ID, role); err != nil {
						return nil, err
					}
				}
			}
			start := true
			cpu, memory := int64(out.CPUm), int64(out.MemoryMB)
			ws, err := c.p.Workspaces.CreateFrom(ctx, r.Tx, r.Actor, targetTeam, published, workspace.WorkspaceCreate{
				Name: text.Clip(out.Title, 128), TemplateID: *out.TemplateID, CPUm: &cpu, MemoryMB: &memory, Start: &start,
				Extensions: workspace.Asked{"canvas": Asked{Activity: out.ID}},
			})
			if err != nil {
				return nil, err
			}
			refreshed, _, _, _, err := c.activity(ctx, r.Tx, r.Actor, in.ID)
			if err != nil {
				return nil, err
			}
			if refreshed.Workspace == nil {
				described, derr := c.p.Workspaces.Out(ctx, r.Tx, ws)
				if derr != nil {
					return nil, derr
				}
				refreshed.Workspace = &described
			}
			return api.Reply(refreshed), nil
		})

	resync := op(http.MethodPost, "/v1/canvas/activities/{id}/sync", "sync_canvas_activity")
	resync.Description = "Take the activity's course files again. Workspaces that have them keep theirs."
	api.Register(a, resync, canvasWrite,
		func(ctx context.Context, r *api.Request, in *struct {
			ID uuid.UUID `path:"id"`
		},
		) (*api.Body[ActivityOut], error) {
			out, _, _, _, err := c.activity(ctx, r.Tx, r.Actor, in.ID)
			if err != nil {
				return nil, err
			}
			if !out.Teaches {
				return nil, apierr.Forbidden("forbidden", "only the course's teachers take its files again")
			}
			if err := store.New(r.Tx).Resync(ctx, in.ID); err != nil {
				return nil, err
			}
			if _, err := c.d.Jobs.Enqueue(ctx, r.Tx, "canvas.snapshot", snapshotOf{Activity: in.ID}, jobs.Options{Key: snapshotJobKey(in.ID)}); err != nil {
				return nil, err
			}
			refreshed, _, _, _, err := c.activity(ctx, r.Tx, r.Actor, in.ID)
			return api.Reply(refreshed), err
		})
}

// activity is an activity as a participant of its course (or member of its
// bound team) sees it.
func (c *Canvas) activity(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID) (ActivityOut, store.CanvasActivity, store.GetCourseRow, bool, error) {
	q := store.New(tx)
	a, err := q.GetActivity(ctx, id)
	notFound := apierr.NotFound("not_found", "no such activity")
	if db.IsNotFound(err) {
		return ActivityOut{}, a, store.GetCourseRow{}, false, notFound
	}
	if err != nil {
		return ActivityOut{}, a, store.GetCourseRow{}, false, err
	}
	course, err := q.GetCourse(ctx, store.GetCourseParams{PlatformID: a.PlatformID, ContextID: a.ContextID})
	if db.IsNotFound(err) {
		return ActivityOut{}, a, course, false, notFound
	}
	if err != nil {
		return ActivityOut{}, a, course, false, err
	}
	enrolledTeaches, err := q.EnrollmentOf(ctx, store.EnrollmentOfParams{
		PlatformID: a.PlatformID, ContextID: a.ContextID, UserID: actor.ID,
	})
	enrolled := err == nil
	if err != nil && !db.IsNotFound(err) {
		return ActivityOut{}, a, course, false, err
	}
	boundLevel := team.None
	if course.ActiveTeamID != nil {
		if boundLevel, err = team.LevelOf(ctx, tx, actor, *course.ActiveTeamID); err != nil {
			return ActivityOut{}, a, course, false, err
		}
	}
	if !enrolled && boundLevel < team.Viewer && !actor.Can(Manage) && !actor.Can(workspace.Read) && !actor.Can(workspace.Maintain) && !actor.Can(workspace.Manage) {
		return ActivityOut{}, a, course, false, notFound
	}
	teaches := enrolled && enrolledTeaches || boundLevel >= team.Admin || actor.Can(Manage)

	creatable, err := q.CreatableTeams(ctx, actor.ID)
	if err != nil {
		return ActivityOut{}, a, course, enrolled, err
	}
	teams := make([]ActivityTeam, 0, len(creatable)+1)
	if course.ActiveTeamID != nil {
		inCreatable := slices.ContainsFunc(creatable, func(r store.CreatableTeamsRow) bool { return r.ID == *course.ActiveTeamID })
		if inCreatable || enrolled {
			teams = append(teams, ActivityTeam{
				ID: *course.ActiveTeamID, Name: course.TeamName, Personal: false, Course: true, Member: inCreatable,
			})
		}
	}
	for _, row := range creatable {
		if course.ActiveTeamID != nil && row.ID == *course.ActiveTeamID {
			continue
		}
		teams = append(teams, ActivityTeam{
			ID: row.ID, Name: row.Name, Personal: row.Personal, Course: false, Member: true,
		})
	}

	manageable := []CourseTeamOption{}
	if teaches {
		if manageable, err = c.manageableTeams(ctx, tx, actor, course.ActiveTeamID, course.TeamName); err != nil {
			return ActivityOut{}, a, course, enrolled, err
		}
	}

	out := ActivityOut{
		ID: a.ID, Title: a.Title, Course: course.Title, CourseTeamID: course.ActiveTeamID,
		CourseTeamName: course.TeamName, Teams: teams, ManageableTeams: manageable,
		TemplateID: a.TemplateID, CPUm: a.CPUm, MemoryMB: a.MemoryMB, Files: []File{},
		State: a.State, SyncState: a.SyncState, StatusMessage: a.StatusMessage, SyncedAt: a.SyncedAt, Teaches: teaches,
	}
	_ = json.Unmarshal(a.Files, &out.Files)
	mine, err := q.WorkspaceOf(ctx, store.WorkspaceOfParams{ActivityID: a.ID, UserID: actor.ID})
	if db.IsNotFound(err) {
		return out, a, course, enrolled, nil
	}
	if err != nil {
		return out, a, course, enrolled, err
	}
	ws, err := c.p.Workspaces.Get(ctx, tx, mine)
	if err != nil {
		return out, a, course, enrolled, err
	}
	described, err := c.p.Workspaces.Out(ctx, tx, ws)
	out.Workspace = &described
	return out, a, course, enrolled, err
}

type snapshotOf struct {
	Activity uuid.UUID `json:"activity"`
}

func snapshotJobKey(activityID uuid.UUID) string {
	return "canvas.snapshot:" + activityID.String()
}

// snapshot takes an activity's course files into the object store, as the
// teacher who placed it, and then forgets the previous ones.
func (c *Canvas) snapshot(ctx context.Context, job *jobs.Job) error {
	in, err := jobs.Decode[snapshotOf](job)
	if err != nil {
		return err
	}
	q := store.New(c.d.Pool)
	a, err := q.GetActivity(ctx, in.Activity)
	if db.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	gen, err := q.BeginSync(ctx, a.ID)
	if db.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	a.RequestedGeneration = gen
	err = c.take(ctx, a)
	if err != nil {
		logging.For("canvas").WarnContext(ctx, "packaging activity files failed", "activity", a.ID, "error", err)
		if recorded := q.BundleFailed(ctx, store.BundleFailedParams{
			ID: a.ID, Generation: gen, StatusMessage: c.activityErrorMessage(err),
		}); recorded != nil {
			return recorded
		}
	}
	return err
}

func (c *Canvas) activityErrorMessage(err error) string {
	errs := c.d.Errors
	if errs == nil {
		errs = apierr.NewErrors()
	}
	failure := errs.Classify(err)
	if failure.Fault || failure.Code == "object_storage_unset" || failure.Code == "object_storage_unreachable" {
		return "failed to package course files; contact an administrator"
	}
	return failure.Message
}

func (c *Canvas) take(ctx context.Context, a store.CanvasActivity) error {
	if !c.d.Objects.Configured() {
		return apierr.Permanent(objectstore.Unset())
	}
	q := store.New(c.d.Pool)
	p, err := q.GetPlatform(ctx, a.PlatformID)
	if err != nil {
		return err
	}
	var chosen []File
	if err := json.Unmarshal(a.Files, &chosen); err != nil {
		return apierr.Permanent(err)
	}
	limit := int64(Section.Of(c.d.Settings).MaxFilesMB) << 20
	var total int64
	for _, f := range chosen {
		if f.Size < 0 {
			return apierr.Permanent(fmt.Errorf("file %s has a negative size", f.ID))
		}
		if f.Size > limit-total {
			return apierr.Invalid("the selected course files exceed the %d MiB limit", limit>>20)
		}
		total += f.Size
	}
	token := ""
	if len(chosen) > 0 {
		if a.CreatedBy == nil {
			return apierr.Invalid("the instructor who created this activity is no longer available; recreate the activity")
		}
		if token, err = c.token(ctx, *a.CreatedBy, p); err != nil {
			return err
		}
	}
	name := fmt.Sprintf("canvas/activities/%s/%d.tar.gz", a.ID, time.Now().UnixNano())
	reader, writer := io.Pipe()
	written := &counter{}
	go func() { writer.CloseWithError(c.pack(ctx, p, token, chosen, limit, io.MultiWriter(writer, written))) }()
	if err := c.d.Objects.Put(ctx, name, reader); err != nil {
		_ = reader.CloseWithError(err)
		return err
	}
	n, err := q.Bundled(ctx, store.BundledParams{
		ID: a.ID, Bundle: name, BundleBytes: written.n, Generation: a.RequestedGeneration,
	})
	if err != nil || n == 0 {
		if c.d.Objects.Available() {
			delCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			_ = c.d.Objects.Delete(delCtx, name)
			cancel()
		}
		return err
	}
	if a.Bundle != "" {
		if err := c.d.Objects.Delete(ctx, a.Bundle); err != nil {
			logging.For("canvas").WarnContext(ctx, "deleting the previous bundle failed", "activity", a.ID, "bundle", a.Bundle, "error", err)
		}
	}
	return nil
}

type platformCleanup struct {
	Activities []uuid.UUID `json:"activities"`
}

func (c *Canvas) cleanupPlatform(ctx context.Context, job *jobs.Job) error {
	if !c.d.Objects.Configured() {
		job.Result = map[string]int{"deleted": 0}
		return nil
	}
	if !c.d.Objects.Available() {
		return objectstore.ErrUnavailable()
	}
	in, err := jobs.Decode[platformCleanup](job)
	if err != nil {
		return apierr.Permanent(err)
	}
	cleaned := 0
	for _, id := range in.Activities {
		if err := c.d.Objects.DeletePrefix(ctx, "canvas/activities/"+id.String()+"/"); err != nil {
			job.Result = map[string]int{"cleaned": cleaned}
			return err
		}
		cleaned++
	}
	job.Result = map[string]int{"cleaned": cleaned}
	return nil
}

const bundleOrphanGrace = 2 * time.Hour

func (c *Canvas) gcBundles(ctx context.Context, job *jobs.Job) error {
	if !c.d.Objects.Configured() {
		job.Result = map[string]string{"skipped": "no object store is configured"}
		return nil
	}
	if !c.d.Objects.Available() {
		return objectstore.ErrUnavailable()
	}
	activeRows, err := store.New(c.d.Pool).ListActiveBundles(ctx)
	if err != nil {
		return err
	}
	active := make(map[string]struct{}, len(activeRows))
	for _, bundle := range activeRows {
		active[bundle] = struct{}{}
	}
	cutoff := time.Now().Add(-bundleOrphanGrace)
	var stale []string
	if err := c.d.Objects.WalkPrefix(ctx, "canvas/activities/", func(obj objectstore.Object) error {
		if _, keep := active[obj.Name]; keep {
			return nil
		}
		if !obj.LastModified.After(cutoff) {
			stale = append(stale, obj.Name)
		}
		return nil
	}); err != nil {
		return err
	}
	deleted := 0
	for _, key := range stale {
		if err := c.d.Objects.Delete(ctx, key); err != nil {
			job.Result = map[string]int{"deleted": deleted}
			return err
		}
		deleted++
	}
	job.Result = map[string]int{"deleted": deleted}
	return nil
}

type counter struct{ n int64 }

func (c *counter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

// pack writes files as a tar.gz archive, under their paths in the course.
func (c *Canvas) pack(ctx context.Context, p store.CanvasPlatform, token string, chosen []File, maxBytes int64, to io.Writer) error {
	zipped := gzip.NewWriter(to)
	archive := tar.NewWriter(zipped)
	var actualTotal int64
	for _, f := range chosen {
		name := path.Clean("/" + f.Path)[1:]
		body, size, err := c.download(ctx, p, f.ID, token)
		if err != nil {
			return err
		}
		if size < 0 {
			size = f.Size
		}
		if size < 0 || size > maxBytes-actualTotal {
			_ = body.Close()
			return apierr.Invalid("the selected course files exceed the %d MiB limit", maxBytes>>20)
		}
		actualTotal += size
		err = archive.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: size, ModTime: time.Now()})
		if err == nil {
			_, err = io.CopyN(archive, body, size)
		}
		if err == nil {
			if _, end := io.CopyN(io.Discard, body, 1); !errors.Is(end, io.EOF) {
				err = errors.New("course file exceeds its declared size or download did not finish")
			}
		}
		_ = body.Close()
		if err != nil {
			return err
		}
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return zipped.Close()
}

var slugged = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	return strings.Trim(slugged.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

// Asked is what a learner's workspace is created with: the activity it is
// for. Told is what the plugin tells about such a workspace.
type (
	Asked struct {
		Activity uuid.UUID `json:"activity"`
	}
	Told struct {
		Activity uuid.UUID `json:"activity"`
		Title    string    `json:"title"`
	}
)

// contribution is the plugin's part in workspaces: those of an activity get
// its course files and resource sizing.
func (c *Canvas) contribution() workspace.Contribution {
	return workspace.Extend(workspace.Contribution{Plugin: Name, Provision: c.served}, workspace.Extension[Asked, Told]{
		Key: "canvas",
		Admit: func(ctx context.Context, tx *db.Tx, w *workspace.Admission, asked *Asked) error {
			if asked == nil {
				return nil
			}
			q := store.New(tx)
			a, err := q.GetActivity(ctx, asked.Activity)
			if db.IsNotFound(err) {
				return apierr.Invalid("extensions.canvas: no such activity")
			}
			if err != nil {
				return err
			}
			_, err = q.EnrollmentOf(ctx, store.EnrollmentOfParams{
				PlatformID: a.PlatformID, ContextID: a.ContextID, UserID: w.Actor.ID,
			})
			enrolled := err == nil
			if err != nil && !db.IsNotFound(err) {
				return err
			}
			if !enrolled && !w.Actor.Can(workspace.Manage) && !w.Actor.Can(Manage) {
				course, cerr := q.GetCourse(ctx, store.GetCourseParams{PlatformID: a.PlatformID, ContextID: a.ContextID})
				if cerr != nil && !db.IsNotFound(cerr) {
					return cerr
				}
				allowed := false
				if cerr == nil && course.ActiveTeamID != nil && *course.ActiveTeamID == w.Team {
					if level, lerr := team.LevelOf(ctx, tx, w.Actor, w.Team); lerr != nil {
						return lerr
					} else if level >= team.Member {
						allowed = true
					}
				}
				if !allowed {
					return apierr.Forbidden("forbidden", "you are not enrolled in this course")
				}
			}
			if a.TemplateID == nil || w.Template == nil || *w.Template != *a.TemplateID {
				return apierr.Invalid("extensions.canvas: an activity's workspace runs its template")
			}
			// What the activity runs, whatever was asked.
			w.CPUm, w.MemoryMB = a.CPUm, a.MemoryMB
			return nil
		},
		Created: func(ctx context.Context, tx *db.Tx, w workspace.Seen, asked *Asked) error {
			if asked == nil || w.Creator == nil {
				return nil
			}
			err := store.New(tx).AddWorkspace(ctx, store.AddWorkspaceParams{ActivityID: asked.Activity, UserID: *w.Creator, WorkspaceID: w.ID})
			if db.IsUniqueViolation(err) {
				return apierr.Conflict("activity_workspace_exists", "you already have a workspace for this activity")
			}
			return err
		},
		Output: func(ctx context.Context, q db.DBTX, ids []string) (map[string]Told, error) {
			rows, err := store.New(q).ActivitiesOfWorkspaces(ctx, ids)
			out := map[string]Told{}
			for _, row := range rows {
				out[row.WorkspaceID] = Told{Activity: row.ID, Title: row.Title}
			}
			return out, err
		},
	})
}

// served hands a workspace of an activity the activity's files.
func (c *Canvas) served(ctx context.Context, q db.DBTX, ws workspace.Seen, p *workspace.Provisioning) error {
	a, err := store.New(q).ActivityOfWorkspace(ctx, ws.ID)
	if db.IsNotFound(err) || err == nil && a.Bundle == "" {
		return nil
	}
	if err != nil {
		return err
	}
	p.Fetch("canvas", slug(a.CourseTitle)+"/"+slug(a.Title), a.Bundle)
	return nil
}
