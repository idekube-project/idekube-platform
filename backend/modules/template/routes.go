package template

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template/store"
)

type RevisionOut struct {
	Number       int32      `json:"number"`
	Status       string     `json:"status" enum:"draft,pending,approved,rejected,withdrawn"`
	Source       string     `json:"source"`
	Spec         Spec       `json:"spec"`
	AuthorID     *uuid.UUID `json:"author_id"`
	AuthorName   *string    `json:"author_name"`
	SubmittedAt  *time.Time `json:"submitted_at"`
	ReviewerID   *uuid.UUID `json:"reviewer_id"`
	ReviewerName *string    `json:"reviewer_name"`
	ReviewedAt   *time.Time `json:"reviewed_at"`
	ReviewNote   string     `json:"review_note"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type TemplateOut struct {
	ID         uuid.UUID  `json:"id"`
	TeamID     *uuid.UUID `json:"team_id" doc:"Null for the platform's own templates, which everyone may use."`
	TeamName   string     `json:"team_name"`
	Name       string     `json:"name" doc:"Of the published revision, or else of the latest one."`
	Visibility string     `json:"visibility" enum:"team,public"`
	Enabled    bool       `json:"enabled"`
	CreatedBy  *uuid.UUID `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	// The revision workspaces are created from.
	Published *RevisionOut `json:"published,omitempty" doc:"The revision workspaces are created from; absent until one is approved."`
	// The revision being written or reviewed, for those who see inside the template.
	Open     *RevisionOut `json:"open,omitempty" doc:"The revision being written or reviewed; only for those who see inside the template."`
	Writable bool         `json:"writable" doc:"Whether the caller may change the template."`
}

func revisionOut(r Revision) (RevisionOut, error) {
	spec, err := Decode(r.Spec)
	return RevisionOut{
		Number: r.Number, Status: r.Status, Source: r.Source, Spec: spec, AuthorID: r.AuthorID,
		AuthorName: r.AuthorName, SubmittedAt: r.SubmittedAt, ReviewerID: r.ReviewerID,
		ReviewerName: r.ReviewerName, ReviewedAt: r.ReviewedAt, ReviewNote: r.ReviewNote,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}, err
}

// output shows templates as far as actor sees them.
func output(ctx context.Context, tx *db.Tx, actor *authz.Principal, rows ...Template) ([]TemplateOut, error) {
	ids := make([]uuid.UUID, len(rows))
	for i, t := range rows {
		ids[i] = t.ID
	}
	current, err := store.New(tx).CurrentRevisions(ctx, ids)
	if err != nil {
		return nil, err
	}
	revisions := map[uuid.UUID][]Revision{}
	for _, r := range current {
		revisions[r.TemplateID] = append(revisions[r.TemplateID], Revision(r))
	}
	levels := map[uuid.UUID]team.Level{}
	levelOf := func(teamID uuid.UUID) (team.Level, error) {
		if level, ok := levels[teamID]; ok {
			return level, nil
		}
		level, err := team.LevelOf(ctx, tx, actor, teamID)
		if err == nil {
			levels[teamID] = level
		}
		return level, err
	}
	out := make([]TemplateOut, len(rows))
	for i, t := range rows {
		seen, err := viewWith(actor, t, levelOf)
		if err != nil {
			return nil, err
		}
		o := TemplateOut{
			ID: t.ID, TeamID: t.TeamID, TeamName: t.TeamName, Name: t.Name, Visibility: t.Visibility,
			Enabled: t.Enabled, CreatedBy: t.CreatedBy, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
		}
		for _, r := range revisions[t.ID] {
			shown, err := revisionOut(r)
			if err != nil {
				return nil, err
			}
			if t.Published != nil && r.Number == *t.Published {
				o.Published = &shown
			} else if seen == inside {
				o.Open = &shown
			}
		}
		writable, err := writableWith(actor, t, levelOf)
		if err != nil {
			return nil, err
		}
		o.Writable = writable
		out[i] = o
	}
	return out, nil
}

func one(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID) (*api.Body[TemplateOut], error) {
	t, err := store.New(tx).GetTemplate(ctx, id)
	if err != nil {
		return nil, err
	}
	out, err := output(ctx, tx, actor, t)
	if err != nil {
		return nil, err
	}
	return api.Reply(out[0]), nil
}

type TemplateCreate struct {
	TeamID api.Nullable[uuid.UUID] `json:"team_id,omitzero" doc:"Defaults to the caller's personal team."`
	Global bool                    `json:"global,omitempty" required:"false" doc:"The platform's own, of no team; needs template:manage."`
	Source string                  `json:"source" minLength:"1" maxLength:"65536" doc:"The document in the template language."`
	Submit bool                    `json:"submit,omitempty" required:"false" doc:"Submit the created revision for review in the same transaction."`
}

type TemplateBatch struct {
	IDs    []uuid.UUID `json:"ids" minItems:"1" maxItems:"500"`
	Action string      `json:"action" enum:"enable,disable,delete"`
}

type TemplateUpdate struct {
	Visibility *string `json:"visibility,omitempty" nullable:"true" enum:"team,public" doc:"Sharing with everyone needs template:review."`
	Enabled    *bool   `json:"enabled,omitempty" nullable:"true"`
}

type DraftIn struct {
	Source string `json:"source" minLength:"1" maxLength:"65536"`
	Submit bool   `json:"submit,omitempty" required:"false" doc:"Submit the saved draft for review in the same transaction."`
}

type CheckIn struct {
	Source string `json:"source" minLength:"1" maxLength:"65536"`
}

type ReviewIn struct {
	Note string `json:"note" required:"false" maxLength:"4000"`
}

type CheckOut struct {
	// The template as it reads, when it reads at all.
	Spec     *Spec     `json:"spec,omitempty" doc:"The template as it reads, absent when it has errors."`
	Problems []Problem `json:"problems"`
}

type AcceleratorOut struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
}

type Example struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Source string `json:"source"`
}

type LanguageOut struct {
	Accelerators []AcceleratorOut `json:"accelerators" doc:"Device classes templates may request."`
	Runtimes     []string         `json:"runtimes" doc:"Runtimes templates may name."`
	Examples     []Example        `json:"examples" doc:"Templates to start from."`
	Extensions   []ExtensionOut   `json:"extensions" doc:"Top-level fields that the plugins which are on add."`
}

type ExtensionOut struct {
	Key    string         `json:"key"`
	Plugin string         `json:"plugin"`
	Schema map[string]any `json:"schema" doc:"JSON Schema of the field's value."`
}

type TemplatePath struct {
	TemplateID uuid.UUID `path:"template_id"`
}

type RevisionPath struct {
	TemplateID uuid.UUID `path:"template_id"`
	Number     int32     `path:"number"`
}

// parse reads a document that is about to be stored; it must have no errors.
func (s *Templates) parse(ctx context.Context, tx *db.Tx, source string) (Parsed, error) {
	offers, err := s.workers.Offered(ctx, tx)
	if err != nil {
		return Parsed{}, err
	}
	parsed := Parse(source, offers, s.active()...)
	return parsed, parsed.Err()
}

// saveDraft writes source into the template's draft, starting one when
// nothing is being written, and returns the saved revision's number and name.
func (s *Templates) saveDraft(ctx context.Context, tx *db.Tx, actor *authz.Principal, t Template, source string) (int32, string, error) {
	parsed, err := s.parse(ctx, tx, source)
	if err != nil {
		return 0, "", err
	}
	q := store.New(tx)
	open, err := q.OpenRevision(ctx, t.ID)
	var number int32
	switch {
	case db.IsNotFound(err):
		created, createErr := q.CreateRevision(ctx, store.CreateRevisionParams{
			TemplateID: t.ID, Source: source, Spec: parsed.Document, Name: parsed.Spec.Name, AuthorID: &actor.ID,
		})
		if createErr != nil {
			return 0, "", createErr
		}
		number = created.Number
	case err != nil:
		return 0, "", err
	case open.Status == "pending":
		return 0, "", apierr.Conflict("under_review", "revision %d is under review; withdraw it to make changes", open.Number)
	default:
		if err := q.UpdateDraft(ctx, store.UpdateDraftParams{
			TemplateID: t.ID, Number: open.Number, Source: source, Spec: parsed.Document, Name: parsed.Spec.Name,
			AuthorID: &actor.ID,
		}); err != nil {
			return 0, "", err
		}
		number = open.Number
	}
	if err := q.RefreshName(ctx, t.ID); err != nil {
		return 0, "", err
	}
	return number, parsed.Spec.Name, nil
}

func withTemplateTeam(ctx context.Context, teamID *uuid.UUID) context.Context {
	if teamID == nil {
		return ctx
	}
	return audit.WithTeam(ctx, *teamID)
}

// submitRevision transitions a draft revision to pending and records its audit
// entry in the caller's transaction.
func (s *Templates) submitRevision(ctx context.Context, tx *db.Tx, actor *authz.Principal, templateID uuid.UUID, teamID *uuid.UUID, number int32, name, status string) error {
	rows, err := store.New(tx).SubmitRevision(ctx, store.SubmitRevisionParams{TemplateID: templateID, Number: number})
	if err := moved(rows, err, Revision{Number: number, Status: status}, "a draft"); err != nil {
		return err
	}
	return s.d.Audit.Record(withTemplateTeam(ctx, teamID), tx, actor, "template.submit", templateID.String(),
		audit.Detail{"name": name, "revision": number})
}

// revision gets a revision of a template the actor sees inside, locking its
// team (if any) and then the template, and re-verifying authorization post-lock.
func revision(ctx context.Context, tx *db.Tx, actor *authz.Principal, in *RevisionPath, requireWrite bool) (Template, Revision, error) {
	t, err := lockTemplate(ctx, tx, actor, in.TemplateID, requireWrite)
	if err != nil {
		return t, Revision{}, err
	}
	r, err := store.New(tx).GetRevision(ctx, store.GetRevisionParams{TemplateID: t.ID, Number: in.Number})
	if db.IsNotFound(err) {
		return t, Revision{}, apierr.NotFound("not_found", "revision not found")
	}
	return t, Revision(r), err
}

// moved reports whether a transition from the given status happened.
func moved(rows int64, err error, r Revision, from string) error {
	if err == nil && rows == 0 {
		return apierr.Conflict("revision_"+r.Status, "revision %d is %s, not %s", r.Number, r.Status, from)
	}
	return err
}

func (s *Templates) routes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "templates") }
	readScope := api.Scoped("templates:read", "workspaces:read", "clusters:read", Read, Author, Review, Manage)
	writeScope := api.Scoped("templates:write", Author, Review, Manage)

	api.Register(a, op(http.MethodGet, "/v1/templates", "list_templates"), readScope,
		func(ctx context.Context, r *api.Request, in *struct {
			api.Paging
			Scope  string    `query:"scope" enum:"usable,team,global,review,all" default:"usable" doc:"usable: what the caller may create workspaces from; team: everything of team_id; global: the platform's own, with template:read; review: what awaits review; all: everything, with template:read."`
			TeamID uuid.UUID `query:"team_id"`
			Q      string    `query:"q"`
		},
		) (*api.Body[api.Page[TemplateOut]], error) {
			switch in.Scope {
			case "team":
				level, err := team.LevelOf(ctx, r.Tx, r.Actor, in.TeamID)
				if err != nil {
					return nil, err
				}
				if level == team.None && !r.Actor.Can(Read) {
					return nil, apierr.NotFound("not_found", "team not found")
				}
			case "review":
				if !r.Actor.Can(Review) {
					return nil, apierr.Forbidden("forbidden", "the review queue needs %s", Review)
				}
			case "all", "global":
				if !r.Actor.Can(Read) {
					return nil, apierr.Forbidden("forbidden", "every template needs %s", Read)
				}
			}
			q := store.New(r.Tx)
			rows, err := q.ListTemplates(ctx, store.ListTemplatesParams{
				Scope: in.Scope, Actor: r.Actor.ID, TeamID: &in.TeamID, Q: in.Q, Lim: in.Limit, Off: in.Offset,
			})
			if err != nil {
				return nil, err
			}
			total, err := q.CountTemplates(ctx, store.CountTemplatesParams{
				Scope: in.Scope, Actor: r.Actor.ID, TeamID: &in.TeamID, Q: in.Q,
			})
			if err != nil {
				return nil, err
			}
			templates := make([]Template, len(rows))
			for i, row := range rows {
				templates[i] = Template(row)
			}
			items, err := output(ctx, r.Tx, r.Actor, templates...)
			if err != nil {
				return nil, err
			}
			return api.Reply(api.Page[TemplateOut]{Items: items, Total: total}), nil
		})

	api.Register(a, api.Created(op(http.MethodPost, "/v1/templates", "create_template")), api.Require(Author),
		func(ctx context.Context, r *api.Request, in *struct{ Body TemplateCreate }) (*api.Body[TemplateOut], error) {
			var owner *uuid.UUID
			switch {
			case in.Body.Global && !r.Actor.Can(Manage):
				return nil, apierr.Forbidden("forbidden", "the platform's own templates need %s", Manage)
			case !in.Body.Global:
				teamID := in.Body.TeamID.Value
				if !in.Body.TeamID.Valid {
					personal, err := team.Personal(ctx, r.Tx, r.Actor.ID)
					if err != nil {
						return nil, err
					}
					teamID = personal
				}
				if err := team.MayCreate(ctx, r.Tx, r.Actor, teamID, Manage); err != nil {
					return nil, err
				}
				if _, err := s.teams.Lock(ctx, r.Tx, teamID); err != nil {
					return nil, err
				}
				if err := team.MayCreate(ctx, r.Tx, r.Actor, teamID, Manage); err != nil {
					return nil, err
				}
				owner = &teamID
			}
			parsed, err := s.parse(ctx, r.Tx, in.Body.Source)
			if err != nil {
				return nil, err
			}
			q := store.New(r.Tx)
			t, err := q.CreateTemplate(ctx, store.CreateTemplateParams{
				TeamID: owner, Name: parsed.Spec.Name, CreatedBy: &r.Actor.ID,
			})
			if err != nil {
				return nil, err
			}
			rev, err := q.CreateRevision(ctx, store.CreateRevisionParams{
				TemplateID: t.ID, Source: in.Body.Source, Spec: parsed.Document, Name: parsed.Spec.Name,
				AuthorID: &r.Actor.ID,
			})
			if err != nil {
				return nil, err
			}
			if err := s.d.Audit.Record(withTemplateTeam(ctx, t.TeamID), r.Tx, r.Actor, "template.create", t.ID.String(),
				audit.Detail{"name": t.Name, "team": owner}); err != nil {
				return nil, err
			}
			if in.Body.Submit {
				if err := s.submitRevision(ctx, r.Tx, r.Actor, t.ID, t.TeamID, rev.Number, rev.Name, rev.Status); err != nil {
					return nil, err
				}
			}
			return one(ctx, r.Tx, r.Actor, t.ID)
		})

	move := op(http.MethodPost, "/v1/templates/{template_id}/move", "move_template")
	move.Description = "Give a template to another team, or to none, making it the platform's own. Needs template:manage and team:manage; workspaces made from it are left as they are."
	api.Register(a, move, api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			TemplatePath
			Body struct {
				TeamID *uuid.UUID `json:"team_id" nullable:"true" doc:"The team it goes to; null makes it the platform's own."`
			}
		},
		) (*api.Body[TemplateOut], error) {
			if !r.Actor.Can(team.Manage) {
				return nil, apierr.Forbidden("forbidden", "moving templates between teams needs %s", team.Manage)
			}
			q := store.New(r.Tx)
			initial, err := q.GetTemplate(ctx, in.TemplateID)
			if db.IsNotFound(err) {
				return nil, notFound()
			}
			if err != nil {
				return nil, err
			}
			// Lock order: teams (ascending UUID) -> templates (matches Templates.release).
			var lockIDs []uuid.UUID
			if initial.TeamID != nil {
				lockIDs = append(lockIDs, *initial.TeamID)
			}
			if in.Body.TeamID != nil {
				lockIDs = append(lockIDs, *in.Body.TeamID)
			}
			lockedTeams, err := team.LockAll(ctx, r.Tx, lockIDs...)
			if err != nil {
				return nil, err
			}
			if initial.TeamID != nil {
				if _, ok := lockedTeams[*initial.TeamID]; !ok {
					return nil, notFound()
				}
			}
			if in.Body.TeamID != nil {
				if _, ok := lockedTeams[*in.Body.TeamID]; !ok {
					return nil, apierr.NotFound("not_found", "team not found")
				}
			}
			if _, err := q.LockTemplate(ctx, in.TemplateID); err != nil {
				if db.IsNotFound(err) {
					return nil, notFound()
				}
				return nil, err
			}
			t, err := q.GetTemplate(ctx, in.TemplateID)
			if db.IsNotFound(err) {
				return nil, notFound()
			}
			if err != nil {
				return nil, err
			}
			if (t.TeamID == nil) != (initial.TeamID == nil) || (t.TeamID != nil && *t.TeamID != *initial.TeamID) {
				return nil, apierr.Conflict("conflict", "template was moved concurrently; try again")
			}
			if err := q.MoveTemplate(ctx, store.MoveTemplateParams{ID: t.ID, TeamID: in.Body.TeamID}); err != nil {
				return nil, err
			}
			if err := s.d.Audit.Record(ctx, r.Tx, r.Actor, "template.move", t.ID.String(),
				audit.Detail{"name": t.Name, "from": t.TeamID, "to": in.Body.TeamID}); err != nil {
				return nil, err
			}
			return one(ctx, r.Tx, r.Actor, t.ID)
		})

	api.Register(a, op(http.MethodGet, "/v1/templates/{template_id}", "get_template"), readScope,
		func(ctx context.Context, r *api.Request, in *TemplatePath) (*api.Body[TemplateOut], error) {
			if _, err := get(ctx, r.Tx, r.Actor, in.TemplateID, catalog); err != nil {
				return nil, err
			}
			return one(ctx, r.Tx, r.Actor, in.TemplateID)
		})

	api.Register(a, op(http.MethodPatch, "/v1/templates/{template_id}", "update_template"), writeScope,
		func(ctx context.Context, r *api.Request, in *struct {
			TemplatePath
			Body TemplateUpdate
		},
		) (*api.Body[TemplateOut], error) {
			id, err := s.update(ctx, r.Tx, r.Actor, in.TemplateID, in.Body)
			if err != nil {
				return nil, err
			}
			return one(ctx, r.Tx, r.Actor, id)
		})

	api.Register(a, op(http.MethodDelete, "/v1/templates/{template_id}", "delete_template"), writeScope,
		func(ctx context.Context, r *api.Request, in *TemplatePath) (*struct{}, error) {
			return nil, s.remove(ctx, r.Tx, r.Actor, in.TemplateID)
		})

	batch := op(http.MethodPost, "/v1/templates/batch", "batch_templates")
	batch.Description = "Enable, disable or delete templates, each as alone: what one cannot do leaves the others done."
	api.Register(a, batch, writeScope,
		func(ctx context.Context, r *api.Request, in *struct{ Body TemplateBatch }) (*api.Body[api.BatchResult], error) {
			// By team, as each locks its team before the template: two batches never wait on each other in a cycle.
			ids, err := store.New(r.Tx).TemplatesByTeam(ctx, in.Body.IDs)
			if err != nil {
				return nil, err
			}
			ids = append(ids, slices.DeleteFunc(slices.Clone(in.Body.IDs), func(id uuid.UUID) bool { return slices.Contains(ids, id) })...)
			result, err := api.Batch(ctx, r.Tx, ids, uuid.UUID.String, func(tx *db.Tx, id uuid.UUID) error {
				if in.Body.Action == "delete" {
					return s.remove(ctx, tx, r.Actor, id)
				}
				enabled := in.Body.Action == "enable"
				_, err := s.update(ctx, tx, r.Actor, id, TemplateUpdate{Enabled: &enabled})
				return err
			})
			return api.Reply(result), err
		})

	api.Register(a, op(http.MethodGet, "/v1/templates/{template_id}/revisions", "list_template_revisions"),
		readScope,
		func(ctx context.Context, r *api.Request, in *TemplatePath) (*api.Body[[]RevisionOut], error) {
			if _, err := get(ctx, r.Tx, r.Actor, in.TemplateID, inside); err != nil {
				return nil, err
			}
			rows, err := store.New(r.Tx).ListRevisions(ctx, in.TemplateID)
			if err != nil {
				return nil, err
			}
			out := make([]RevisionOut, len(rows))
			for i, row := range rows {
				if out[i], err = revisionOut(row); err != nil {
					return nil, err
				}
			}
			return api.Reply(out), nil
		})

	api.Register(a, op(http.MethodPut, "/v1/templates/{template_id}/draft", "save_template_draft"), writeScope,
		func(ctx context.Context, r *api.Request, in *struct {
			TemplatePath
			Body DraftIn
		},
		) (*api.Body[TemplateOut], error) {
			t, err := writable(ctx, r.Tx, r.Actor, in.TemplateID)
			if err != nil {
				return nil, err
			}
			number, name, err := s.saveDraft(ctx, r.Tx, r.Actor, t, in.Body.Source)
			if err != nil {
				return nil, err
			}
			if in.Body.Submit {
				if err := s.submitRevision(ctx, r.Tx, r.Actor, t.ID, t.TeamID, number, name, "draft"); err != nil {
					return nil, err
				}
			}
			return one(ctx, r.Tx, r.Actor, t.ID)
		})

	api.Register(a, op(http.MethodDelete, "/v1/templates/{template_id}/draft", "discard_template_draft"),
		writeScope,
		func(ctx context.Context, r *api.Request, in *TemplatePath) (*api.Body[TemplateOut], error) {
			t, err := writable(ctx, r.Tx, r.Actor, in.TemplateID)
			if err != nil {
				return nil, err
			}
			q := store.New(r.Tx)
			open, err := q.OpenRevision(ctx, t.ID)
			if db.IsNotFound(err) || err == nil && open.Status != "draft" {
				return nil, apierr.NotFound("not_found", "the template has no draft")
			}
			if err != nil {
				return nil, err
			}
			count, err := q.CountRevisions(ctx, t.ID)
			if err != nil {
				return nil, err
			}
			if count == 1 {
				return nil, apierr.Conflict("last_revision", "the draft is all the template has; delete the template instead")
			}
			if _, err := q.DeleteDraft(ctx, store.DeleteDraftParams{TemplateID: t.ID, Number: open.Number}); err != nil {
				return nil, err
			}
			if err := q.RefreshName(ctx, t.ID); err != nil {
				return nil, err
			}
			return one(ctx, r.Tx, r.Actor, t.ID)
		})

	revisionOp := func(action string) api.Op {
		return op(http.MethodPost, "/v1/templates/{template_id}/revisions/{number}/"+action, action+"_template_revision")
	}

	api.Register(a, revisionOp("submit"), writeScope,
		func(ctx context.Context, r *api.Request, in *RevisionPath) (*api.Body[TemplateOut], error) {
			t, rev, err := revision(ctx, r.Tx, r.Actor, in, true)
			if err != nil {
				return nil, err
			}
			// What the cluster offers may have changed since the draft was saved.
			if _, err := s.parse(ctx, r.Tx, rev.Source); err != nil {
				return nil, err
			}
			if err := s.submitRevision(ctx, r.Tx, r.Actor, t.ID, t.TeamID, rev.Number, rev.Name, rev.Status); err != nil {
				return nil, err
			}
			return one(ctx, r.Tx, r.Actor, t.ID)
		})

	api.Register(a, revisionOp("withdraw"), writeScope,
		func(ctx context.Context, r *api.Request, in *RevisionPath) (*api.Body[TemplateOut], error) {
			t, rev, err := revision(ctx, r.Tx, r.Actor, in, true)
			if err != nil {
				return nil, err
			}
			rows, err := store.New(r.Tx).WithdrawRevision(ctx, store.WithdrawRevisionParams{TemplateID: t.ID, Number: rev.Number})
			if err := moved(rows, err, rev, "pending"); err != nil {
				return nil, err
			}
			if err := s.d.Audit.Record(withTemplateTeam(ctx, t.TeamID), r.Tx, r.Actor, "template.withdraw", t.ID.String(),
				audit.Detail{"name": rev.Name, "revision": rev.Number}); err != nil {
				return nil, err
			}
			return one(ctx, r.Tx, r.Actor, t.ID)
		})

	type reviewInput struct {
		RevisionPath
		Body *ReviewIn
	}
	review := func(approve bool) func(context.Context, *api.Request, *reviewInput) (*api.Body[TemplateOut], error) {
		return func(ctx context.Context, r *api.Request, in *reviewInput) (*api.Body[TemplateOut], error) {
			t, rev, err := revision(ctx, r.Tx, r.Actor, &in.RevisionPath, false)
			if err != nil {
				return nil, err
			}
			note := ""
			if in.Body != nil {
				note = in.Body.Note
			}
			status, action := "rejected", "template.reject"
			// Who wrote a revision does not let it in alone: another reviews it,
			// unless they manage every template anyway.
			if approve && rev.AuthorID != nil && *rev.AuthorID == r.Actor.ID && !r.Actor.Can(Manage) {
				return nil, apierr.Forbidden("own_revision", "another reviewer approves what you wrote")
			}
			if approve {
				status, action = "approved", "template.approve"
				if _, err := s.parse(ctx, r.Tx, rev.Source); err != nil {
					return nil, err
				}
			} else if note == "" {
				return nil, apierr.Invalid("tell the author why the revision is rejected")
			}
			q := store.New(r.Tx)
			rows, err := q.ReviewRevision(ctx, store.ReviewRevisionParams{
				Status: status, ReviewerID: &r.Actor.ID, Note: note, TemplateID: t.ID, Number: rev.Number,
			})
			if err := moved(rows, err, rev, "pending"); err != nil {
				return nil, err
			}
			if approve {
				if err := q.Publish(ctx, store.PublishParams{ID: t.ID, Published: &rev.Number}); err != nil {
					return nil, err
				}
				if err := q.RefreshName(ctx, t.ID); err != nil {
					return nil, err
				}
			}
			if err := s.d.Audit.Record(withTemplateTeam(ctx, t.TeamID), r.Tx, r.Actor, action, t.ID.String(),
				audit.Detail{"name": rev.Name, "revision": rev.Number, "note": note}); err != nil {
				return nil, err
			}
			return one(ctx, r.Tx, r.Actor, t.ID)
		}
	}
	api.Register(a, revisionOp("approve"), api.Require(Review), review(true))
	api.Register(a, revisionOp("reject"), api.Require(Review), review(false))

	api.Register(a, op(http.MethodGet, "/v1/template-language", "get_template_language"), readScope,
		func(ctx context.Context, r *api.Request, in *struct{}) (*api.Body[LanguageOut], error) {
			cfg, err := s.workers.Offered(ctx, r.Tx)
			if err != nil {
				return nil, err
			}
			out := LanguageOut{
				Accelerators: []AcceleratorOut{}, Runtimes: cfg.Runtimes, Examples: examples(), Extensions: []ExtensionOut{},
			}
			for _, e := range s.active() {
				out.Extensions = append(out.Extensions, ExtensionOut{Key: e.Key, Plugin: e.Plugin, Schema: e.Schema})
			}
			for _, a := range cfg.Accelerators {
				out.Accelerators = append(out.Accelerators, AcceleratorOut{Name: a.Name, Title: a.Title, Description: a.Description})
			}
			return api.Reply(out), nil
		})

	api.Register(a, op(http.MethodPost, "/v1/template-language/check", "check_template"), api.Require(Author),
		func(ctx context.Context, r *api.Request, in *struct{ Body CheckIn }) (*api.Body[CheckOut], error) {
			offers, err := s.workers.Offered(ctx, r.Tx)
			if err != nil {
				return nil, err
			}
			parsed := Parse(in.Body.Source, offers, s.active()...)
			out := CheckOut{Problems: parsed.Problems}
			if out.Problems == nil {
				out.Problems = []Problem{}
			}
			if parsed.Err() == nil {
				out.Spec = &parsed.Spec
			}
			return api.Reply(out), nil
		})
}

// update changes how a template actor may change is shared and whether it
// is offered.
func (s *Templates) update(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID, in TemplateUpdate) (uuid.UUID, error) {
	t, err := writable(ctx, tx, actor, id)
	if err != nil {
		return id, err
	}
	row := store.UpdateTemplateParams{ID: t.ID, Visibility: t.Visibility, Enabled: t.Enabled}
	if in.Visibility != nil {
		if err := ValidateVisibility(t.TeamID, *in.Visibility); err != nil {
			return id, err
		}
		if *in.Visibility == "public" && !actor.Can(Review) && !actor.Can(Manage) {
			return id, apierr.Forbidden("forbidden", "sharing a template with everyone needs %s", Review)
		}
		row.Visibility = *in.Visibility
	}
	if in.Enabled != nil {
		row.Enabled = *in.Enabled
	}
	if err := store.New(tx).UpdateTemplate(ctx, row); err != nil {
		return id, err
	}
	return id, s.d.Audit.Record(withTemplateTeam(ctx, t.TeamID), tx, actor, "template.update", t.ID.String(),
		audit.Detail{"name": t.Name, "visibility": row.Visibility, "enabled": row.Enabled})
}

// remove deletes a template actor may change.
func (s *Templates) remove(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID) error {
	t, err := writable(ctx, tx, actor, id)
	if err != nil {
		return err
	}
	if err := store.New(tx).DeleteTemplate(ctx, t.ID); err != nil {
		return err
	}
	return s.d.Audit.Record(withTemplateTeam(ctx, t.TeamID), tx, actor, "template.delete", t.ID.String(), audit.Detail{"name": t.Name})
}
