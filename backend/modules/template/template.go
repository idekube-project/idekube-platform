// Package template owns what workspaces are created from: documents in the
// template language, written in teams and reviewed before anyone runs them.
package template

import (
	"context"
	"embed"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template/store"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
)

//go:embed migrations/*.sql
var migrations embed.FS

const (
	Read   = "template:read"
	Manage = "template:manage"
	Author = "template:author"
	Review = "template:review"
)

var override = team.Override{Read: Read, Manage: Manage}

type (
	Template = store.GetTemplateRow
	Revision = store.ListRevisionsRow
)

type Templates struct {
	d          *module.Deps
	teams      *team.Teams
	workers    *workers.Workers
	extensions []Extension
}

// Extend adds a field to the template language; called at assembly only.
func (s *Templates) Extend(e Extension) {
	s.extensions = append(s.extensions, e)
}

// active is the extensions of the plugins that are on.
func (s *Templates) active() []Extension {
	var on []Extension
	for _, e := range s.extensions {
		if s.d.Plugins.On(e.Plugin) {
			on = append(on, e)
		}
	}
	return on
}

func New(d *module.Deps, teams *team.Teams, fleet *workers.Workers) *Templates {
	return &Templates{d: d, teams: teams, workers: fleet}
}

// view is how much of a template someone sees.
type view int

const (
	hidden view = iota
	// Its published revision, to create workspaces from.
	catalog
	// Its drafts, reviews and history as well.
	inside
)

func viewWith(actor *authz.Principal, t Template, levelOf func(uuid.UUID) (team.Level, error)) (view, error) {
	if actor.Can(Read) || actor.Can(Review) || actor.Can(Manage) {
		return inside, nil
	}
	level := team.None
	if t.TeamID != nil {
		var err error
		if level, err = levelOf(*t.TeamID); err != nil {
			return hidden, err
		}
	}
	switch {
	case level >= team.Viewer:
		return inside, nil
	// The platform's own templates are for everyone.
	case t.Published != nil && t.Enabled && (t.Visibility == "public" || t.TeamID == nil):
		return catalog, nil
	}
	return hidden, nil
}

func viewOf(ctx context.Context, tx *db.Tx, actor *authz.Principal, t Template) (view, error) {
	return viewWith(actor, t, func(teamID uuid.UUID) (team.Level, error) {
		return team.LevelOf(ctx, tx, actor, teamID)
	})
}

func notFound() error { return apierr.NotFound("not_found", "template not found") }

// get returns a template the actor sees at least as far as at.
func get(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID, at view) (Template, error) {
	t, err := store.New(tx).GetTemplate(ctx, id)
	if db.IsNotFound(err) {
		return t, notFound()
	}
	if err != nil {
		return t, err
	}
	seen, err := viewOf(ctx, tx, actor, t)
	if err == nil && seen < at {
		err = notFound()
	}
	return t, err
}

func writableWith(actor *authz.Principal, t Template, levelOf func(uuid.UUID) (team.Level, error)) (bool, error) {
	switch {
	case actor.Can(Manage):
		return true, nil
	case !actor.Can(Author) || t.TeamID == nil:
		return false, nil
	}
	level, err := levelOf(*t.TeamID)
	if err != nil {
		return false, err
	}
	own := t.CreatedBy != nil && *t.CreatedBy == actor.ID
	return level >= team.Admin || level == team.Member && own, nil
}

// mayWrite checks that actor may change a template: its creator in its
// team, or an admin of that team, holding template:author; the platform's
// own templates, only those who manage templates.
func mayWrite(ctx context.Context, tx *db.Tx, actor *authz.Principal, t Template) error {
	switch {
	case actor.Can(Manage):
		return nil
	case !actor.Can(Author):
		return apierr.Forbidden("forbidden", "writing templates needs %s", Author)
	case t.TeamID == nil:
		return apierr.Forbidden("forbidden", "the platform's own templates need %s", Manage)
	}
	return team.Authorize(ctx, tx, actor, *t.TeamID, t.CreatedBy, true, override)
}

// lockTemplate acquires locks in fixed order (owning team -> template) and
// re-checks visibility and optional write authorization against the locked row.
func lockTemplate(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID, requireWrite bool) (Template, error) {
	initial, err := get(ctx, tx, actor, id, inside)
	if err != nil {
		return Template{}, err
	}
	if requireWrite {
		if err := mayWrite(ctx, tx, actor, initial); err != nil {
			return Template{}, err
		}
	}
	// Lock order: teams -> templates (matches Templates.release and move_template).
	if initial.TeamID != nil {
		if _, err := team.Lock(ctx, tx, *initial.TeamID); err != nil {
			if apierr.IsNotFound(err) {
				return Template{}, notFound()
			}
			return Template{}, err
		}
	}
	if _, err := store.New(tx).LockTemplate(ctx, id); err != nil {
		if db.IsNotFound(err) {
			return Template{}, notFound()
		}
		return Template{}, err
	}
	t, err := store.New(tx).GetTemplate(ctx, id)
	if db.IsNotFound(err) {
		return Template{}, notFound()
	}
	if err != nil {
		return Template{}, err
	}
	seen, err := viewOf(ctx, tx, actor, t)
	if err != nil {
		return Template{}, err
	}
	if seen < inside {
		return Template{}, notFound()
	}
	if requireWrite {
		if err := mayWrite(ctx, tx, actor, t); err != nil {
			return Template{}, err
		}
	}
	// If moved concurrently to a different team whose lock we do not hold,
	// fail cleanly rather than mutating unlocked or inverting lock order.
	if t.TeamID != nil && (initial.TeamID == nil || *t.TeamID != *initial.TeamID) {
		return Template{}, apierr.Conflict("conflict", "template was moved concurrently; try again")
	}
	return t, nil
}

// writable gets a template to change and locks it under its owning team.
func writable(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID) (Template, error) {
	return lockTemplate(ctx, tx, actor, id, true)
}

// Published is a template revision workspaces are created from.
type Published struct {
	Template uuid.UUID
	Number   int32
	// The document as JSON, which a workspace keeps a copy of.
	Document json.RawMessage
	Spec     Spec
}

func published(ctx context.Context, tx db.DBTX, t Template) (Published, bool, error) {
	if t.Published == nil || !t.Enabled {
		return Published{}, false, nil
	}
	r, err := store.New(tx).GetRevision(ctx, store.GetRevisionParams{TemplateID: t.ID, Number: *t.Published})
	if err != nil {
		return Published{}, false, err
	}
	spec, err := Decode(r.Spec)
	return Published{Template: t.ID, Number: r.Number, Document: r.Spec, Spec: spec}, true, err
}

// Usable returns what actor may create a workspace from.
func Usable(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID) (Published, error) {
	t, err := get(ctx, tx, actor, id, catalog)
	if err != nil {
		return Published{}, err
	}
	p, ok, err := published(ctx, tx, t)
	if err == nil && !ok {
		err = apierr.NotFound("template_unavailable", "the template is disabled or has no published revision")
	}
	return p, err
}

// UsableBy lists, as the API shows them, the first templates actor may
// create workspaces from, for a plugin that has them chosen.
func UsableBy(ctx context.Context, tx *db.Tx, actor *authz.Principal, limit int32) ([]TemplateOut, error) {
	rows, err := store.New(tx).ListTemplates(ctx, store.ListTemplatesParams{Scope: "usable", Actor: actor.ID, TeamID: &uuid.Nil, Lim: limit})
	if err != nil {
		return nil, err
	}
	templates := make([]Template, len(rows))
	for i, row := range rows {
		templates[i] = Template(row)
	}
	return output(ctx, tx, actor, templates...)
}

// Latest returns the revision a template now publishes, if it is still in use.
func Latest(ctx context.Context, tx db.DBTX, id uuid.UUID) (Published, bool, error) {
	t, err := store.New(tx).GetTemplate(ctx, id)
	if db.IsNotFound(err) {
		return Published{}, false, nil
	}
	if err != nil {
		return Published{}, false, err
	}
	return published(ctx, tx, t)
}

// PublishedAt returns a revision of a template that was published, if the
// template is still in use.
func PublishedAt(ctx context.Context, tx db.DBTX, id uuid.UUID, number int32) (Published, bool, error) {
	t, err := store.New(tx).GetTemplate(ctx, id)
	if db.IsNotFound(err) || err == nil && (!t.Enabled || t.Published == nil || number > *t.Published) {
		return Published{}, false, nil
	}
	if err != nil {
		return Published{}, false, err
	}
	r, err := store.New(tx).GetRevision(ctx, store.GetRevisionParams{TemplateID: id, Number: number})
	if db.IsNotFound(err) {
		return Published{}, false, nil
	}
	if err != nil {
		return Published{}, false, err
	}
	if RevisionStatus(r.Status) != RevApproved {
		return Published{}, false, nil
	}
	spec, err := Decode(r.Spec)
	return Published{Template: id, Number: r.Number, Document: r.Spec, Spec: spec}, true, err
}

// Enforced returns what a template publishes now, for actor to have every
// workspace made from it take: its people, who may change it.
func Enforced(ctx context.Context, tx *db.Tx, actor *authz.Principal, id uuid.UUID) (Published, error) {
	t, err := writable(ctx, tx, actor, id)
	if err != nil {
		return Published{}, err
	}
	p, ok, err := published(ctx, tx, t)
	if err == nil && !ok {
		err = apierr.Conflict("template_unavailable", "the template is disabled or has no published revision")
	}
	return p, err
}

// release deletes the templates of a team that goes away; workspaces keep
// their copies.
func (s *Templates) release(ctx context.Context, tx *db.Tx, teamID uuid.UUID) error {
	ids, err := store.New(tx).ListTeamTemplates(ctx, &teamID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := store.New(tx).DeleteTemplate(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Templates) Module() *module.Module {
	return &module.Module{
		Name:       "template",
		Migrations: module.Migrations(migrations),
		Actions:    []string{"template.create", "template.update", "template.delete", "template.submit", "template.withdraw", "template.approve", "template.reject", "template.move"},
		Routes:     s.routes,
		Notices:    notices,
		Permissions: []authz.Permission{
			{Name: Author, Description: "Write templates in one's teams and submit them for review."},
			{Name: Review, Description: "Approve or reject submitted templates, and share templates with everyone."},
			{Name: Read, Description: "See the templates of every team, with their drafts and history."},
			{Name: Manage, Description: "Change, disable and delete the templates of every team."},
		},
		Grants: map[string][]string{
			authz.Default:       {Author},
			"template_reviewer": {Review, Read},
			"admin":             {Author, Review, Read, Manage},
			"operator":          {Read},
			"monitor":           {Read},
			"auditor":           {Read},
		},
		Constraints: map[string]*apierr.Error{
			"uq_template_revisions_open": apierr.Conflict("revision_open",
				"a revision of the template is being written or reviewed"),
		},
		Release: s.release,
	}
}
