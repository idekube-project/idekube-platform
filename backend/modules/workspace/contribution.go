package workspace

import (
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/reconcile"
	"github.com/idekube-project/idekube-platform/backend/core/schema"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/storage"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

// Seen is a workspace as a contribution sees it: a copy, so that changing
// it changes nothing.
type Seen struct {
	ID       string
	Team     uuid.UUID
	Creator  *uuid.UUID
	Template *uuid.UUID
	Worker   uuid.UUID
	// Whether it is in its creator's personal team: only there is what is
	// handed to it the creator's alone.
	CreatorsOwn bool
	// Its spec, as the template revision it runs had it.
	Spec json.RawMessage
}

func seen(ws Workspace) Seen {
	w := ws.Workspace
	return Seen{ID: w.ID, Team: w.TeamID, Creator: w.CreatedBy, Template: w.TemplateID, Worker: w.WorkerID,
		CreatorsOwn: ws.CreatorsOwn, Spec: w.Spec}
}

// Admission is a workspace about to be created, as contributions check it.
type Admission struct {
	Seen
	Actor *authz.Principal
	// What it runs with: a contribution may change it, e.g. to what an
	// activity runs.
	CPUm, MemoryMB int32
}

// Contribution is what a plugin, or a module, adds to workspaces. Every hook
// is optional and is skipped while the plugin is off.
type Contribution struct {
	Plugin string
	// Spec adds to what a worker runs for the workspace. It runs whenever the
	// workspace is reconciled: a running one is not applied again unless its
	// row changes, so what it adds must follow from the row and what Reapply
	// is asked for.
	Spec func(ctx context.Context, q db.DBTX, w Seen, spec *workerv1.WorkspaceSpec) error
	// Provision adds to what the workspace starts with. Whatever it reads
	// raises the workspaces' config_revision when it changes.
	Provision func(ctx context.Context, q db.DBTX, w Seen, p *Provisioning) error
	// Sidecar adds anything else to what the workspace's sidecar serves, as
	// the worker's contract has it: for the platform's own modules, which
	// change with that contract. Its config_revision is raised likewise.
	Sidecar func(ctx context.Context, q db.DBTX, w Seen, cfg *workerv1.SidecarConfig) error
	// Manages names, of the workspaces among ids, those it changes as parts
	// of something of its own, e.g. the nodes of a cluster: nobody changes
	// those alone, lest they come apart. What the platform does by itself,
	// e.g. stopping an idle workspace, and what is done through Start, Stop
	// and the like is not refused.
	Manages func(ctx context.Context, q db.DBTX, ids []string) (map[string]Manager, error)

	extension *extension
}

// Provisioning is what a workspace starts with besides its image, as its
// sidecar sets it up: a contribution adds to it without knowing how a
// worker is told.
type Provisioning struct{ cfg *workerv1.SidecarConfig }

// Env sets a variable of the workspace's processes; a later one of the same
// name wins.
func (p *Provisioning) Env(name, value string) { p.cfg.Env[name] = value }

// GitCloneOptions shapes how a repository is cloned and how its credentials
// are exposed inside the workspace.
type GitCloneOptions struct {
	Mode    string
	Shallow bool
}

// GitCredential is a repository-scoped credential served by the sidecar over
// IPC without writing it to disk.
type GitCredential struct {
	Protocol string
	Host     string
	Path     string
	Username string
	Password string
	Mode     string
	StepID   string
}

// Clone has a Git repository cloned into dir (relative to the workspace's home,
// or an absolute path under a mounted volume), once: id names the step among
// the workspace's.
func (p *Provisioning) Clone(id, dir, url, ref string) {
	p.CloneWith(id, dir, url, ref, GitCloneOptions{})
}

// CloneWith has a Git repository cloned into dir with explicit mode and depth options.
func (p *Provisioning) CloneWith(id, dir, url, ref string, opts GitCloneOptions) {
	p.cfg.Provision = append(p.cfg.Provision, &workerv1.Provision{
		Id: id, Dir: dir, Source: &workerv1.Provision_Git{Git: &workerv1.GitSource{
			Url: url, Ref: ref, Shallow: opts.Shallow, Mode: opts.Mode,
		}},
	})
}

// Fetch has an archive of the object store unpacked into dir, under the
// workspace's home, once: the workspace may then read that blob, and no
// other.
func (p *Provisioning) Fetch(id, dir, blob string) {
	p.cfg.Provision = append(p.cfg.Provision, &workerv1.Provision{
		Id: id, Dir: dir, Source: &workerv1.Provision_Fetch{Fetch: &workerv1.FetchSource{Blob: blob}},
	})
}

// GitCredentials are what git signs in to hosts with, as lines of its
// credential store.
func (p *Provisioning) GitCredentials(lines string) { p.cfg.GitCredentials = lines }

// GitRepoCredential grants the sidecar an in-memory credential scoped strictly
// to one repository attached to the workspace.
func (p *Provisioning) GitRepoCredential(c GitCredential) {
	p.cfg.GitRepoCredentials = append(p.cfg.GitRepoCredentials, &workerv1.GitCredential{
		Protocol: c.Protocol,
		Host:     c.Host,
		Path:     c.Path,
		Username: c.Username,
		Password: c.Password,
		Mode:     c.Mode,
		StepId:   c.StepID,
	})
}

// GitIdentity sets the default author name and email git uses for commits when
// the user has not configured their own.
func (p *Provisioning) GitIdentity(name, email string) {
	if name == "" && email == "" {
		return
	}
	p.cfg.GitIdentity = &workerv1.GitIdentity{Name: name, Email: email}
}

// Extension is a plugin's part of a workspace under its key: what may be
// asked of it when a workspace is created, and what it tells about one.
// The API describes both by their Go types.
type Extension[Asked, Told any] struct {
	Key string
	// Admit checks a workspace about to be created, and may set it up, with
	// what was asked, nil when nothing was. It runs in the creating
	// transaction once the team is locked, before quota is checked; rows of
	// the plugin it locks come after the team and before the workspace.
	Admit func(ctx context.Context, tx *db.Tx, a *Admission, asked *Asked) error
	// Created keeps what the plugin holds about a new workspace.
	Created func(ctx context.Context, tx *db.Tx, w Seen, asked *Asked) error
	// Output tells about the workspaces among ids that it has something about.
	Output func(ctx context.Context, q db.DBTX, ids []string) (map[string]Told, error)
}

// extension is an Extension with its types put aside.
type extension struct {
	key         string
	asked, told reflect.Type
	admit       func(ctx context.Context, tx *db.Tx, a *Admission, raw json.RawMessage) error
	created     func(ctx context.Context, tx *db.Tx, w Seen, raw json.RawMessage) error
	output      func(ctx context.Context, q db.DBTX, ids []string) (map[string]any, error)
}

// Extend gives a contribution its part of a workspace under e.Key.
func Extend[Asked, Told any](c Contribution, e Extension[Asked, Told]) Contribution {
	decode := func(raw json.RawMessage) (*Asked, error) {
		if raw == nil {
			return nil, nil
		}
		var zero Asked
		asked, err := schema.Decode(raw, zero)
		if err != nil {
			return nil, apierr.Invalid("extensions.%s: %v", e.Key, err)
		}
		return &asked, nil
	}
	x := &extension{key: e.Key, asked: reflect.TypeFor[Asked](), told: reflect.TypeFor[Told]()}
	if e.Admit != nil {
		x.admit = func(ctx context.Context, tx *db.Tx, a *Admission, raw json.RawMessage) error {
			asked, err := decode(raw)
			if err != nil {
				return err
			}
			return e.Admit(ctx, tx, a, asked)
		}
	}
	if e.Created != nil {
		x.created = func(ctx context.Context, tx *db.Tx, w Seen, raw json.RawMessage) error {
			asked, err := decode(raw)
			if err != nil {
				return err
			}
			return e.Created(ctx, tx, w, asked)
		}
	}
	if e.Output != nil {
		x.output = func(ctx context.Context, q db.DBTX, ids []string) (map[string]any, error) {
			told, err := e.Output(ctx, q, ids)
			out := make(map[string]any, len(told))
			for id, t := range told {
				out[id] = t
			}
			return out, err
		}
	}
	c.extension = x
	return c
}

// Manager is what a workspace is changed through instead of alone.
type Manager = storage.Manager

// Contribute adds a plugin's part to workspaces; called at assembly only.
func (s *Workspaces) Contribute(c Contribution) {
	s.contributions = append(s.contributions, c)
}

// extensions are the contributions' parts under their keys, whether their
// plugins are on or not, by the Go type of what each is asked or tells.
func (s *Workspaces) extensions(told bool) map[string]reflect.Type {
	types := map[string]reflect.Type{}
	for _, c := range s.contributions {
		if x := c.extension; x != nil {
			types[x.key] = x.asked
			if told {
				types[x.key] = x.told
			}
		}
	}
	return types
}

// active is the contributions of the plugins that are on.
func (s *Workspaces) active() []Contribution {
	var on []Contribution
	for _, c := range s.contributions {
		if s.d.Plugins.On(c.Plugin) {
			on = append(on, c)
		}
	}
	return on
}

// admitted lets the contributions check and set up a workspace about to be
// created, with what was asked of each.
func (s *Workspaces) admitted(ctx context.Context, tx *db.Tx, a *Admission, asked map[string]json.RawMessage) error {
	active := s.active()
	for key := range asked {
		if !slices.ContainsFunc(active, func(c Contribution) bool { return c.extension != nil && c.extension.key == key }) {
			return apierr.Invalid("feature %q is not enabled", key)
		}
	}
	for _, c := range active {
		if c.extension == nil || c.extension.admit == nil {
			continue
		}
		if err := c.extension.admit(ctx, tx, a, asked[c.extension.key]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Workspaces) created(ctx context.Context, tx *db.Tx, w Seen, asked map[string]json.RawMessage) error {
	for _, c := range s.active() {
		if c.extension == nil || c.extension.created == nil {
			continue
		}
		if err := c.extension.created(ctx, tx, w, asked[c.extension.key]); err != nil {
			return err
		}
	}
	return nil
}

// act gets a workspace someone is to change, unless it is changed only
// through what manages it.
func (s *Workspaces) act(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string) (Workspace, error) {
	ws, _, err := s.actLocked(ctx, tx, actor, id)
	return ws, err
}

func (s *Workspaces) actLocked(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string) (Workspace, team.Team, error) {
	return s.actWith(ctx, tx, actor, id, ReadOverride(actor))
}

// maintain gets a workspace someone may start, stop or delete, unless it is
// changed only through what manages it.
func (s *Workspaces) maintain(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string) (Workspace, error) {
	ws, _, err := s.maintainLocked(ctx, tx, actor, id)
	return ws, err
}

func (s *Workspaces) maintainLocked(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string) (Workspace, team.Team, error) {
	return s.actWith(ctx, tx, actor, id, MaintainOverride(actor))
}

func (s *Workspaces) actWith(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, ov team.Override) (Workspace, team.Team, error) {
	ws, locked, err := s.fetchWithTeam(ctx, tx, actor, id, true, ov)
	if err != nil {
		return ws, locked, err
	}
	managers, err := s.managers(ctx, tx, []string{id})
	if m, ok := managers[id]; ok {
		return ws, locked, apierr.Conflict("workspace_managed", "the workspace is part of %s %q, and changes only with it", m.Kind, m.Name)
	}
	return ws, locked, err
}

// Act gets a workspace actor is to change, as the API does for its routes:
// for a module that changes something of it, e.g. its variables.
func (s *Workspaces) Act(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string) (Workspace, error) {
	return s.act(ctx, tx, actor, id)
}

// Maintain gets a workspace actor may start, stop or delete, as the API does
// for operational lifecycle routes.
func (s *Workspaces) Maintain(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string) (Workspace, error) {
	return s.maintain(ctx, tx, actor, id)
}

// managers are what manage the workspaces among ids that are managed.
func (s *Workspaces) managers(ctx context.Context, q db.DBTX, ids []string) (map[string]Manager, error) {
	out := map[string]Manager{}
	for _, c := range s.active() {
		if c.Manages == nil || len(ids) == 0 {
			continue
		}
		managed, err := c.Manages(ctx, q, ids)
		if err != nil {
			return nil, err
		}
		maps.Copy(out, managed)
	}
	return out, nil
}

// describeHint carries already-verified facts from a mutation handler so
// describedWith skips redundant queries while the team row lock is held.
type describeHint struct {
	idle      *IdleOut
	unmanaged bool
}

// described is how workspaces are shown, with what the contributions add.
func (s *Workspaces) described(ctx context.Context, q db.DBTX, rows ...Workspace) ([]WorkspaceOut, error) {
	return s.describedWith(ctx, q, describeHint{}, rows...)
}

func (s *Workspaces) describedWith(ctx context.Context, q db.DBTX, hint describeHint, rows ...Workspace) ([]WorkspaceOut, error) {
	if len(rows) == 0 {
		return []WorkspaceOut{}, nil
	}
	described := make([]WorkspaceOut, len(rows))
	ids := make([]string, len(rows))
	var limitsByTeam map[uuid.UUID]IdleOut
	if hint.idle != nil && len(rows) == 1 {
		limitsByTeam = map[uuid.UUID]IdleOut{rows[0].Workspace.TeamID: *hint.idle}
	} else {
		seenTeams := make(map[uuid.UUID]struct{}, len(rows))
		teamIDs := make([]uuid.UUID, 0, len(rows))
		for _, ws := range rows {
			if _, ok := seenTeams[ws.Workspace.TeamID]; !ok {
				seenTeams[ws.Workspace.TeamID] = struct{}{}
				teamIDs = append(teamIDs, ws.Workspace.TeamID)
			}
		}
		var err error
		limitsByTeam, err = s.idleByTeams(ctx, q, teamIDs)
		if err != nil {
			return nil, err
		}
	}
	sidecars := map[uuid.UUID]string{}
	for i, ws := range rows {
		o, err := out(ws)
		if err != nil {
			return nil, err
		}
		lc := computeLifecycle(ws.Workspace, ws.Worker.Domain != "", limitsByTeam[ws.Workspace.TeamID])
		o.EffectiveIdleTimeoutS = lc.EffectiveIdleTimeoutS
		o.IdleStopAt = lc.IdleStopAt
		o.IdleStopReason = lc.IdleStopReason
		o.StrictIdle = lc.StrictIdle
		o.DisconnectTimeoutS = lc.DisconnectTimeoutS
		o.DisconnectedAt = lc.DisconnectedAt
		o.EffectiveMaxRuntimeS = lc.EffectiveMaxRuntimeS
		o.MaxRuntimeStopAt = lc.MaxRuntimeStopAt
		if ws.Workspace.DeletedAt == nil && Desired(ws.Workspace.Desired) == DesiredRunning {
			image, ok := sidecars[ws.Worker.ID]
			if !ok {
				cfg, err := s.workers.Effective(ws.Worker.Overrides)
				if err != nil {
					return nil, err
				}
				image = workers.SidecarImage(cfg.Sidecar.Image, ws.Worker.AgentVersion)
				sidecars[ws.Worker.ID] = image
			}
			o.SidecarOutdated = ws.Workspace.SidecarImage != image
		}
		described[i], ids[i] = o, ws.Workspace.ID
	}
	if !hint.unmanaged {
		managers, err := s.managers(ctx, q, ids)
		if err != nil {
			return nil, err
		}
		for i := range described {
			if m, ok := managers[ids[i]]; ok {
				described[i].Managed = &m
			}
		}
	}
	for _, c := range s.active() {
		if c.extension == nil || c.extension.output == nil || len(ids) == 0 {
			continue
		}
		parts, err := c.extension.output(ctx, q, ids)
		if err != nil {
			return nil, err
		}
		for i := range described {
			if part, ok := parts[ids[i]]; ok {
				described[i].Extensions[c.extension.key] = part
			}
		}
	}
	return described, nil
}

// contributed adds what the contributions run with a workspace.
func (s *Workspaces) contributed(ctx context.Context, q db.DBTX, ws Workspace, spec *workerv1.WorkspaceSpec) error {
	for _, c := range s.active() {
		if c.Spec == nil {
			continue
		}
		if err := c.Spec(ctx, q, seen(ws), spec); err != nil {
			return err
		}
	}
	return nil
}

func (s *Workspaces) served(ctx context.Context, q db.DBTX, ws Workspace, cfg *workerv1.SidecarConfig) error {
	for _, c := range s.active() {
		if c.Provision != nil {
			if err := c.Provision(ctx, q, seen(ws), &Provisioning{cfg: cfg}); err != nil {
				return err
			}
		}
		if c.Sidecar != nil {
			if err := c.Sidecar(ctx, q, seen(ws), cfg); err != nil {
				return err
			}
		}
	}
	return nil
}

// toggled has the sidecars of running workspaces ask again for what they
// serve when a plugin that adds to it turns on or off.
func (s *Workspaces) toggled(ctx context.Context, tx *db.Tx, name string, _ bool) error {
	ours := func(c Contribution) bool { return c.Plugin == name }
	if slices.ContainsFunc(s.contributions, func(c Contribution) bool { return ours(c) && c.Spec != nil }) {
		if err := s.ReapplyRunning(ctx, tx); err != nil {
			return err
		}
	}
	if !slices.ContainsFunc(s.contributions, func(c Contribution) bool { return ours(c) && (c.Provision != nil || c.Sidecar != nil) }) {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE workspaces SET config_revision = nextval('workspace_config_revisions')
		WHERE desired = 'running' AND deleted_at IS NULL`)
	if err == nil {
		s.NudgeRevisions(tx)
	}
	return err
}

// Reapply has a workspace's worker run it again as soon as the caller's
// transaction commits, e.g. because what a plugin adds to its spec changed.
func (s *Workspaces) Reapply(ctx context.Context, tx *db.Tx, id string) error {
	return reconcile.Request(ctx, tx, table, id, s.d.Bus.PublishAfter(reconcile.Topic))
}

// ReapplyRunning does as Reapply for every running workspace.
func (s *Workspaces) ReapplyRunning(ctx context.Context, tx *db.Tx) error {
	_, err := tx.Exec(ctx, `UPDATE workspaces SET generation = generation + 1
		WHERE desired = 'running' AND deleted_at IS NULL`)
	tx.OnCommit(s.d.Bus.PublishAfter(reconcile.Topic))
	return err
}

// ReapplyWorker does as Reapply for every running workspace of a worker.
func (s *Workspaces) ReapplyWorker(ctx context.Context, tx *db.Tx, worker uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE workspaces SET generation = generation + 1
		WHERE desired = 'running' AND deleted_at IS NULL AND worker_id = $1`, worker)
	tx.OnCommit(s.d.Bus.PublishAfter(reconcile.Topic))
	return err
}

// Find returns a workspace actor may see, or with write one they may also
// change, to read what only they may, e.g. to open it. Nothing is locked:
// to change it, see Act.
func (s *Workspaces) Find(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, write bool) (Workspace, error) {
	ws, err := s.get(ctx, tx, actor, id, false)
	if err != nil || !write {
		return ws, err
	}
	if ws.Workspace.DeletedAt != nil {
		return ws, apierr.NotFound("not_found", "workspace not found")
	}
	return ws, s.MayOpen(ctx, tx, actor, ws)
}

// Revise has the sidecars of the workspaces someone created in their personal
// team ask again for what they serve, in the caller's transaction: what a
// plugin adds there for that person changed, e.g. their credentials.
func (s *Workspaces) Revise(ctx context.Context, q db.DBTX, creator uuid.UUID) error {
	_, err := q.Exec(ctx, `UPDATE workspaces SET config_revision = nextval('workspace_config_revisions')
		WHERE created_by = $1 AND team_id = (SELECT id FROM teams WHERE personal_user_id = $1)`, creator)
	if err == nil {
		s.NudgeRevisions(q)
	}
	return err
}

// Reconfigure has the sidecars of the workspaces given ask again for what
// they serve, in the caller's transaction: what a module adds there for
// them changed, e.g. the other nodes of their cluster.
func (s *Workspaces) Reconfigure(ctx context.Context, q db.DBTX, ids []string) error {
	_, err := q.Exec(ctx, `UPDATE workspaces SET config_revision = nextval('workspace_config_revisions')
		WHERE id = ANY($1)`, ids)
	if err == nil {
		s.NudgeRevisions(q)
	}
	return err
}

// Start, Stop and Delete act on a workspace for a plugin that decides that
// for it, e.g. for the group it is part of, even when it is managed. The
// caller has authorized actor, nil for the platform itself, and locked the
// workspace's team.
func (s *Workspaces) Start(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string) (Workspace, error) {
	ws, err := s.held(ctx, tx, id)
	if err != nil {
		return ws, err
	}
	return s.start(ctx, tx, actor, ws, nil)
}

// Stop stops a workspace for the reason given, as Start says.
func (s *Workspaces) Stop(ctx context.Context, tx *db.Tx, actor *authz.Principal, id, reason string) (Workspace, error) {
	ws, err := s.held(ctx, tx, id)
	if err != nil {
		return ws, err
	}
	return s.stop(ctx, tx, actor, ws, reason)
}

// Update changes a workspace, as Start says.
func (s *Workspaces) Update(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, in WorkspaceUpdate) (Workspace, error) {
	ws, err := s.held(ctx, tx, id)
	if err != nil {
		return ws, err
	}
	return s.update(ctx, tx, actor, ws, nil, in)
}

// SetMounts has a workspace mount exactly the volumes given, as Start says.
func (s *Workspaces) SetMounts(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string, want []storage.Mount) (Workspace, error) {
	ws, err := s.held(ctx, tx, id)
	if err != nil {
		return ws, err
	}
	return s.remount(ctx, tx, actor, ws, want)
}

// Fits checks that count workspaces such as the one given have room on its
// worker at once, e.g. before a plugin starts a group of them that go all
// or none: those meant to run already count as taken.
func (s *Workspaces) Fits(ctx context.Context, tx *db.Tx, id string, count int64) error {
	ws, err := s.held(ctx, tx, id)
	if err != nil {
		return err
	}
	w := ws.Workspace
	spec, err := template.Decode(w.Spec)
	if err != nil {
		return err
	}
	needs := together(need(spec, w, ""), count)
	extraFeatures, err := s.mountFeatures(ctx, tx, w.ID)
	if err != nil {
		return err
	}
	needs.Features = appendFeatures(needs.Features, extraFeatures...)
	_, err = s.workers.Offers(ctx, tx, w.WorkerID, needs)
	return err
}

// Delete deletes a workspace, as Start says.
func (s *Workspaces) Delete(ctx context.Context, tx *db.Tx, actor *authz.Principal, id string) error {
	ws, err := s.held(ctx, tx, id)
	if err != nil {
		return err
	}
	return s.delete(ctx, tx, actor, ws)
}

func (s *Workspaces) held(ctx context.Context, tx *db.Tx, id string) (Workspace, error) {
	ws, err := read(ctx, tx, id, true)
	if db.IsNotFound(err) || err == nil && ws.Workspace.DeletedAt != nil {
		return ws, apierr.NotFound("not_found", "workspace not found")
	}
	return ws, err
}

// extensionKeys lists the keys asked, for errors and audit records.
func extensionKeys(asked map[string]json.RawMessage) string {
	return strings.Join(slices.Sorted(maps.Keys(asked)), ",")
}

// Create creates a workspace as actor would through the API, e.g. for a
// plugin that creates one on someone's behalf; its plugin asks under
// in.Extensions.
func (s *Workspaces) Create(ctx context.Context, tx *db.Tx, actor *authz.Principal, team uuid.UUID, in WorkspaceCreate) (Workspace, error) {
	return s.create(ctx, tx, actor, team, in)
}

// CreateFrom creates a workspace as Create does, from a published template
// revision the caller has already authorized for actor.
func (s *Workspaces) CreateFrom(ctx context.Context, tx *db.Tx, actor *authz.Principal, team uuid.UUID,
	published template.Published, in WorkspaceCreate,
) (Workspace, error) {
	in.TemplateID = published.Template
	return s.createFrom(ctx, tx, actor, team, published, in)
}

// Out describes a workspace as the API does.
func (s *Workspaces) Out(ctx context.Context, tx *db.Tx, ws Workspace) (WorkspaceOut, error) {
	described, err := s.described(ctx, tx, ws)
	if err != nil {
		return WorkspaceOut{}, err
	}
	return described[0], nil
}

// Get reads a workspace without asking whether anyone may see it.
func (s *Workspaces) Get(ctx context.Context, q db.DBTX, id string) (Workspace, error) {
	return store.New(q).GetWorkspace(ctx, id)
}
