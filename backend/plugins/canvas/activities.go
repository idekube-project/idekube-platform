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

type DeepLinkOut struct {
	Course string `json:"course"`
	// Who the LMS says is placing, and whether they connected an account.
	Person     string `json:"person"`
	Connected  bool   `json:"connected" doc:"Whether the teacher connected an account of the platform; until then they can do nothing else."`
	Authorized bool   `json:"authorized" doc:"Whether the teacher allowed the platform to read their course files."`
	// Whether the platform can read course files at all.
	Files bool `json:"files" doc:"Whether the platform can read course files at all: it has a developer key for the REST API."`
}

type ActivityIn struct {
	Title      string    `json:"title" minLength:"1" maxLength:"200"`
	TemplateID uuid.UUID `json:"template_id"`
	CPUm       int32     `json:"cpu_m" minimum:"100"`
	MemoryMB   int32     `json:"memory_mb" minimum:"128"`
	Files      []File    `json:"files" maxItems:"500"`
}

type Placed struct {
	// Where to post jwt, as the form field JWT, to place the activity.
	ReturnURL string `json:"return_url" doc:"Where to post jwt, as the form field JWT, to place the activity in the LMS."`
	JWT       string `json:"jwt"`
}

type ActivityOut struct {
	ID         uuid.UUID  `json:"id"`
	Title      string     `json:"title"`
	Course     string     `json:"course"`
	TeamID     uuid.UUID  `json:"team_id"`
	TemplateID *uuid.UUID `json:"template_id"`
	CPUm       int32      `json:"cpu_m"`
	MemoryMB   int32      `json:"memory_mb"`
	Files      []File     `json:"files"`
	// pending until the course files are taken, then ready, or failed.
	State         string     `json:"state" enum:"pending,ready,failed"`
	StatusMessage string     `json:"status_message"`
	SyncedAt      *time.Time `json:"synced_at"`
	// Whether the caller may change it: they teach the course.
	Teaches   bool                    `json:"teaches" doc:"Whether the caller teaches the course and may change it."`
	Workspace *workspace.WorkspaceOut `json:"workspace" doc:"The caller's workspace for it, if they have one."`
}

// launchOf is what a launch said, while it is kept.
func (c *Canvas) launchOf(ctx context.Context, id string) (Launch, store.CanvasPlatform, error) {
	client := c.d.Bus.Client
	raw, err := client.Do(ctx, client.B().Get().Key(c.launchedKey(id)).Build()).ToString()
	var l Launch
	if err != nil || json.Unmarshal([]byte(raw), &l) != nil {
		return l, store.CanvasPlatform{}, apierr.NotFound("not_found", "the launch expired; start again from the LMS")
	}
	p, err := store.New(c.d.Pool).GetPlatform(ctx, l.Platform)
	return l, p, err
}

// placing is a teacher placing an activity, and the account they connected,
// none until they do: the picker's link stands for them inside the LMS's
// frame, where the platform's session does not reach.
func (c *Canvas) placing(ctx context.Context, q db.DBTX, id string) (Launch, store.CanvasPlatform, *authz.Principal, error) {
	l, p, err := c.launchOf(ctx, id)
	if err == nil && l.ReturnURL == "" {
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
				Course: l.Course, Person: cmpOr(l.Name, l.Email), Connected: actor != nil,
				Files: p.APIClientID != "" && p.APIClientSecret != nil,
			}
			if actor != nil {
				_, err = store.New(r.Tx).GetToken(ctx, store.GetTokenParams{UserID: actor.ID, PlatformID: p.ID})
				out.Authorized = err == nil
				if db.IsNotFound(err) {
					err = nil
				}
			}
			return api.Reply(out), err
		})

	api.Register(a, op(http.MethodPost, "/v1/canvas/deep-links/{id}/authorize", "authorize_canvas_files"), api.Public,
		func(ctx context.Context, _ *api.Request, in *struct {
			ID string `path:"id"`
		},
		) (*api.Body[struct {
			URL string `json:"url" doc:"Where to open a window in which the teacher allows the platform to read their files."`
		}], error) {
			_, p, actor, err := c.placer(ctx, c.d.Pool, in.ID)
			if err != nil {
				return nil, err
			}
			address, err := c.authorization(ctx, actor.ID, p)
			return api.Reply(struct {
				URL string `json:"url" doc:"Where to open a window in which the teacher allows the platform to read their files."`
			}{address}), err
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
			listed, err := files(ctx, p, course.APIID, token)
			if _, known := errors.AsType[*apierr.Error](err); err != nil && !known {
				err = apierr.New(http.StatusBadGateway, "lms_failed", "the LMS did not list the files: %v", err)
			}
			if err != nil {
				return nil, err
			}
			return api.Reply(listed), nil
		})

	place := op(http.MethodPost, "/v1/canvas/deep-links/{id}", "place_canvas_activity")
	place.Description = "Make an activity of the course and answer the LMS with a link to it, signed by the platform."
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
			course, err := store.New(r.Tx).GetCourse(ctx, store.GetCourseParams{PlatformID: p.ID, ContextID: session.Context})
			if err != nil {
				return nil, err
			}
			if _, err := template.Usable(ctx, r.Tx, actor, in.Body.TemplateID); err != nil {
				return nil, err
			}
			listed, err := json.Marshal(in.Body.Files)
			if err != nil {
				return nil, err
			}
			created, err := store.New(r.Tx).CreateActivity(ctx, store.CreateActivityParams{
				TeamID: course.TeamID, Title: in.Body.Title, TemplateID: &in.Body.TemplateID, CPUm: in.Body.CPUm,
				MemoryMB: in.Body.MemoryMB, Files: listed, CreatedBy: &actor.ID,
			})
			if err != nil {
				return nil, err
			}
			if _, err := c.d.Jobs.Enqueue(ctx, r.Tx, "canvas.snapshot", snapshotOf{Activity: created.ID}, jobs.Options{}); err != nil {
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
			signed, err := c.sign(ctx, response)
			if err != nil {
				return nil, err
			}
			client := c.d.Bus.Client
			r.Tx.OnCommit(func(ctx context.Context) { client.Do(ctx, client.B().Del().Key(c.launchedKey(in.ID)).Build()) })
			return api.Reply(Placed{ReturnURL: session.ReturnURL, JWT: signed}), c.d.Audit.Record(ctx, r.Tx, actor,
				"canvas.place", created.ID.String(), audit.Detail{"title": created.Title, "team": course.TeamID})
		})

	api.Register(a, op(http.MethodGet, "/v1/canvas/activities/{id}", "get_canvas_activity"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			ID uuid.UUID `path:"id"`
		},
		) (*api.Body[ActivityOut], error) {
			out, err := c.activity(ctx, r.Tx, r.Actor, in.ID)
			return api.Reply(out), err
		})

	api.Register(a, op(http.MethodPost, "/v1/canvas/activities/{id}/workspace", "start_canvas_activity"), api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			ID uuid.UUID `path:"id"`
		},
		) (*api.Body[ActivityOut], error) {
			out, err := c.activity(ctx, r.Tx, r.Actor, in.ID)
			if err != nil || out.Workspace != nil {
				return api.Reply(out), err
			}
			if out.TemplateID == nil {
				return nil, apierr.Conflict("activity_template_gone", "the activity's template was deleted; ask the teacher")
			}
			start := true
			cpu, memory := int64(out.CPUm), int64(out.MemoryMB)
			ws, err := c.p.Workspaces.Create(ctx, r.Tx, r.Actor, out.TeamID, workspace.WorkspaceCreate{
				Name: text.Clip(out.Title, 128), TemplateID: *out.TemplateID, CPUm: &cpu, MemoryMB: &memory, Start: &start,
				Extensions: workspace.Asked{"canvas": Asked{Activity: out.ID}},
			})
			if err != nil {
				return nil, err
			}
			described, err := c.p.Workspaces.Out(ctx, r.Tx, ws)
			out.Workspace = &described
			return api.Reply(out), err
		})

	resync := op(http.MethodPost, "/v1/canvas/activities/{id}/sync", "sync_canvas_activity")
	resync.Description = "Take the activity's course files again. Workspaces that have them keep theirs."
	api.Register(a, resync, api.Authenticated,
		func(ctx context.Context, r *api.Request, in *struct {
			ID uuid.UUID `path:"id"`
		},
		) (*api.Body[ActivityOut], error) {
			out, err := c.activity(ctx, r.Tx, r.Actor, in.ID)
			if err != nil {
				return nil, err
			}
			if !out.Teaches {
				return nil, apierr.Forbidden("forbidden", "only the course's teachers take its files again")
			}
			if err := store.New(r.Tx).Resync(ctx, in.ID); err != nil {
				return nil, err
			}
			_, err = c.d.Jobs.Enqueue(ctx, r.Tx, "canvas.snapshot", snapshotOf{Activity: in.ID}, jobs.Options{Key: "canvas.snapshot:" + in.ID.String()})
			return api.Reply(out), err
		})
}

// activity is an activity as a member of its course sees it.
func (c *Canvas) activity(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID) (ActivityOut, error) {
	q := store.New(tx)
	a, err := q.GetActivity(ctx, id)
	notFound := apierr.NotFound("not_found", "no such activity")
	if db.IsNotFound(err) {
		return ActivityOut{}, notFound
	}
	if err != nil {
		return ActivityOut{}, err
	}
	level, err := team.LevelIn(ctx, tx, a.TeamID, actor.ID)
	if err != nil {
		return ActivityOut{}, err
	}
	if level < team.Viewer {
		return ActivityOut{}, notFound
	}
	course, err := q.CourseOfTeam(ctx, a.TeamID)
	if err != nil {
		return ActivityOut{}, err
	}
	out := ActivityOut{
		ID: a.ID, Title: a.Title, Course: course.Title, TeamID: a.TeamID, TemplateID: a.TemplateID, CPUm: a.CPUm,
		MemoryMB: a.MemoryMB, Files: []File{}, State: a.State, StatusMessage: a.StatusMessage, SyncedAt: a.SyncedAt,
		Teaches: level >= team.Admin,
	}
	_ = json.Unmarshal(a.Files, &out.Files)
	mine, err := q.WorkspaceOf(ctx, store.WorkspaceOfParams{ActivityID: a.ID, UserID: actor.ID})
	if db.IsNotFound(err) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	ws, err := c.p.Workspaces.Get(ctx, tx, mine)
	if err != nil {
		return out, err
	}
	described, err := c.p.Workspaces.Out(ctx, tx, ws)
	out.Workspace = &described
	return out, err
}

type snapshotOf struct {
	Activity uuid.UUID `json:"activity"`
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
	err = c.take(ctx, a)
	if err != nil {
		if recorded := q.BundleFailed(ctx, store.BundleFailedParams{ID: a.ID, StatusMessage: err.Error()}); recorded != nil {
			return recorded
		}
	}
	return err
}

func (c *Canvas) take(ctx context.Context, a store.CanvasActivity) error {
	if !c.d.Objects.Configured() {
		return apierr.Permanent(objectstore.Unset())
	}
	q := store.New(c.d.Pool)
	course, err := q.CourseOfTeam(ctx, a.TeamID)
	if err != nil {
		return err
	}
	p, err := q.GetPlatform(ctx, course.PlatformID)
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
		total += f.Size
	}
	if total > limit {
		return apierr.Permanent(fmt.Errorf("the files add up to %d MiB, more than %d MiB", total>>20, limit>>20))
	}
	token := ""
	if len(chosen) > 0 {
		if a.CreatedBy == nil {
			return apierr.Permanent(fmt.Errorf("the teacher who placed it is gone; place it again"))
		}
		if token, err = c.token(ctx, *a.CreatedBy, p); err != nil {
			return err
		}
	}
	name := fmt.Sprintf("canvas/activities/%s/%d.tar.gz", a.ID, time.Now().UnixNano())
	reader, writer := io.Pipe()
	written := &counter{}
	go func() { writer.CloseWithError(pack(ctx, p, token, chosen, limit, io.MultiWriter(writer, written))) }()
	if err := c.d.Objects.Put(ctx, name, reader); err != nil {
		_ = reader.CloseWithError(err)
		return err
	}
	if err := q.Bundled(ctx, store.BundledParams{ID: a.ID, Bundle: name, BundleBytes: written.n}); err != nil {
		return err
	}
	if a.Bundle != "" {
		if err := c.d.Objects.Delete(ctx, a.Bundle); err != nil {
			logging.For("canvas").WarnContext(ctx, "deleting the previous bundle failed", "activity", a.ID, "bundle", a.Bundle, "error", err)
		}
	}
	return nil
}

type counter struct{ n int64 }

func (c *counter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

// pack writes files as a tar.gz archive, under their paths in the course.
func pack(ctx context.Context, p store.CanvasPlatform, token string, chosen []File, maxBytes int64, to io.Writer) error {
	zipped := gzip.NewWriter(to)
	archive := tar.NewWriter(zipped)
	var actualTotal int64
	for _, f := range chosen {
		name := path.Clean("/" + f.Path)[1:]
		body, size, err := download(ctx, p, f.ID, token)
		if err != nil {
			return err
		}
		if size < 0 {
			_ = body.Close()
			return apierr.Permanent(fmt.Errorf("file %s reported negative size %d", f.ID, size))
		}
		actualTotal += size
		if actualTotal > maxBytes {
			_ = body.Close()
			return apierr.Permanent(fmt.Errorf("the files add up to %d MiB, more than %d MiB", actualTotal>>20, maxBytes>>20))
		}
		err = archive.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: size, ModTime: time.Now()})
		if err == nil {
			_, err = io.CopyN(archive, body, size)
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
// its files, and a course's learners create workspaces only from activities.
func (c *Canvas) contribution() workspace.Contribution {
	return workspace.Extend(workspace.Contribution{Plugin: Name, Provision: c.served}, workspace.Extension[Asked, Told]{
		Key: "canvas",
		Admit: func(ctx context.Context, tx *db.Tx, w *workspace.Admission, asked *Asked) error {
			q := store.New(tx)
			if _, err := q.CourseOfTeam(ctx, w.Team); db.IsNotFound(err) {
				if asked != nil {
					return apierr.Invalid("extensions.canvas: the team is not a course")
				}
				return nil
			} else if err != nil {
				return err
			}
			if asked == nil {
				level, err := team.LevelIn(ctx, tx, w.Team, w.Actor.ID)
				if err != nil || level >= team.Admin || w.Actor.Can(workspace.Manage) {
					return err
				}
				return apierr.Forbidden("course_activity_only", "in a course, learners start workspaces from its activities")
			}
			a, err := q.GetActivity(ctx, asked.Activity)
			if db.IsNotFound(err) || err == nil && a.TeamID != w.Team {
				return apierr.Invalid("extensions.canvas: not an activity of the course")
			}
			if err != nil {
				return err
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
