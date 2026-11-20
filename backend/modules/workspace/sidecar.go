package workspace

import (
	"context"
	"crypto/subtle"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

// sidecar is what a workspace's sidecar serves, asked by the agent of the
// workspace's worker for a sidecar that presented the workspace's access token.
func (s *Workspaces) sidecar(ctx context.Context, worker uuid.UUID, in *workerv1.Sidecar) (*workerv1.SidecarConfig, error) {
	q := store.New(s.d.Pool)
	ws, err := q.GetWorkspace(ctx, in.Workspace)
	w := ws.Workspace
	if db.IsNotFound(err) || err == nil && (w.WorkerID != worker || w.DeletedAt != nil || w.AccessToken == "" ||
		subtle.ConstantTimeCompare([]byte(w.AccessToken), []byte(in.AccessToken)) != 1) {
		return nil, errors.New("not the sidecar of a workspace of this worker")
	}
	if err != nil {
		return nil, err
	}
	out := &workerv1.SidecarConfig{Revision: w.ConfigRevision, Env: map[string]string{}}
	spec, err := template.Decode(w.Spec)
	if err != nil {
		return nil, err
	}
	for _, t := range spec.Tasks {
		out.Tasks = append(out.Tasks, &workerv1.Task{Name: t.Name, Init: t.Init, Command: t.Command})
	}
	if out.AuthorizedKeys, err = s.authorizedKeys(ctx, ws, spec); err != nil {
		return nil, err
	}
	return out, s.served(ctx, s.d.Pool, ws, out)
}

// blobTTL is how long a workspace may read a blob it fetches with the URL
// it is given; a step that needs longer asks again.
const blobTTL = 15 * time.Minute

// blob is where a workspace reads a blob that one of its provisioning steps
// fetches: it may read nothing else.
func (s *Workspaces) blob(ctx context.Context, worker uuid.UUID, in *workerv1.Blob) (*workerv1.BlobURL, error) {
	cfg, err := s.sidecar(ctx, worker, &workerv1.Sidecar{Workspace: in.Workspace, AccessToken: in.AccessToken})
	if err != nil {
		return nil, err
	}
	if in.Blob == "" || !slices.ContainsFunc(cfg.Provision, func(p *workerv1.Provision) bool { return p.GetFetch().GetBlob() == in.Blob }) {
		return nil, errors.New("not a blob this workspace fetches")
	}
	on, err := s.workers.Config(ctx, s.d.Pool, worker)
	if err != nil {
		return nil, err
	}
	url, err := s.d.Objects.Presign(ctx, in.Blob, blobTTL, on.ObjectStorageEndpoint)
	return &workerv1.BlobURL{Url: url}, err
}

// authorizedKeys are the SSH keys of the workspace's creator, as long as the
// template serves SSH, the creator's account is active and they may still
// open the workspace.
func (s *Workspaces) authorizedKeys(ctx context.Context, ws store.GetWorkspaceRow, spec template.Spec) (string, error) {
	w := ws.Workspace
	if w.CreatedBy == nil || !ws.CreatorActive || !slices.ContainsFunc(spec.Endpoints, func(e template.Endpoint) bool { return e.Protocol == "ssh" }) {
		return "", nil
	}
	level, err := team.LevelIn(ctx, s.d.Pool, w.TeamID, *w.CreatedBy)
	if err != nil || level < team.Member {
		return "", err
	}
	return user.AuthorizedKeys(ctx, s.d.Pool, *w.CreatedBy)
}

// revisions are those of what the sidecars of a worker's running workspaces
// serve, for its agents to have each sidecar ask again when its own changed.
func (s *Workspaces) revisions(ctx context.Context, q db.DBTX, worker uuid.UUID) (proto.Message, error) {
	rows, err := store.New(q).Revisions(ctx, worker)
	if err != nil {
		return nil, err
	}
	told := &workerv1.Revisions{Workspaces: map[string]int64{}}
	for _, row := range rows {
		told.Workspaces[row.ID] = row.ConfigRevision
	}
	return told, nil
}
