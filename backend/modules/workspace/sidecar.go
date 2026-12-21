package workspace

import (
	"context"
	"crypto/subtle"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

// sidecar is what a workspace's sidecar serves, asked by the agent of the
// workspace's worker for a sidecar that presented the workspace's access token.
func (s *Workspaces) sidecar(ctx context.Context, worker uuid.UUID, in *workerv1.Sidecar) (*workerv1.SidecarConfig, error) {
	q := store.New(s.d.Pool)
	ws, err := q.GetWorkspace(ctx, in.Workspace)
	w := ws.Workspace
	denied := errors.New("not the sidecar of a workspace of this worker")
	if db.IsNotFound(err) || err == nil && (w.WorkerID != worker || w.DeletedAt != nil) {
		return nil, denied
	}
	if err != nil {
		return nil, err
	}
	tokens, err := s.tokens(w)
	if err != nil {
		return nil, err
	}
	if tokens.Access == "" || subtle.ConstantTimeCompare([]byte(tokens.Access), []byte(in.AccessToken)) != 1 {
		return nil, denied
	}
	out := &workerv1.SidecarConfig{Revision: w.ConfigRevision, Env: map[string]string{}}
	spec, err := template.Decode(w.Spec)
	if err != nil {
		return nil, err
	}
	for _, t := range spec.Tasks {
		out.Tasks = append(out.Tasks, &workerv1.Task{Name: t.Name, Init: t.Init, Command: t.Command, Root: t.Root})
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

// authorizedKeys returns the authorized_keys file for a workspace's SSH server:
// the creator's account keys (when active and still a team member) merged and
// deduplicated with workspace-level ssh_keys. Only served when the template
// declares an SSH endpoint; disabling the owner of a personal workspace revokes
// all SSH access immediately.
func (s *Workspaces) authorizedKeys(ctx context.Context, ws store.GetWorkspaceRow, spec template.Spec) (string, error) {
	w := ws.Workspace
	if !slices.ContainsFunc(spec.Endpoints, func(e template.Endpoint) bool { return e.Protocol == "ssh" }) {
		return "", nil
	}
	if ws.Personal && !ws.CreatorActive {
		return "", nil
	}
	var lines []string
	seen := map[string]bool{}
	appendLine := func(line string) {
		line = strings.TrimSpace(line)
		if line == "" || seen[line] {
			return
		}
		seen[line] = true
		lines = append(lines, line)
	}
	if w.CreatedBy != nil && ws.CreatorActive {
		level, err := team.LevelIn(ctx, s.d.Pool, w.TeamID, *w.CreatedBy)
		if err != nil {
			return "", err
		}
		if level >= team.Member {
			accountKeys, err := user.AuthorizedKeys(ctx, s.d.Pool, *w.CreatedBy)
			if err != nil {
				return "", err
			}
			for line := range strings.SplitSeq(accountKeys, "\n") {
				appendLine(line)
			}
		}
	}
	for _, key := range decodeSSHKeys(w.SshKeys) {
		appendLine(key)
	}
	if len(lines) == 0 {
		return "", nil
	}
	return strings.Join(lines, "\n") + "\n", nil
}

// revisions are those of what the sidecars of a worker's running workspaces
// serve, for its agents to configure each sidecar again when its own
// changed. They are read again only when their digest changed, or a while
// passed: a worker of thousands of running workspaces is asked every few
// seconds.
func (s *Workspaces) revisions(ctx context.Context, q db.DBTX, worker uuid.UUID) (proto.Message, error) {
	digest, err := store.New(q).RevisionsDigest(ctx, worker)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	read, ok := s.read[worker]
	s.mu.Unlock()
	if ok && read.digest == digest && time.Since(read.at) < rereadRevisions {
		return read.told, nil
	}
	rows, err := store.New(q).Revisions(ctx, worker)
	if err != nil {
		return nil, err
	}
	told := &workerv1.Revisions{Workspaces: map[string]int64{}}
	for _, row := range rows {
		told.Workspaces[row.ID] = row.ConfigRevision
	}
	now := time.Now()
	s.mu.Lock()
	for id, entry := range s.read {
		if now.Sub(entry.at) > 2*rereadRevisions {
			delete(s.read, id)
		}
	}
	s.read[worker] = revisionsRead{digest: digest, at: now, told: told}
	s.mu.Unlock()
	return told, nil
}

// rereadRevisions bounds how long the revisions of a worker are trusted
// without being read again.
const rereadRevisions = 5 * time.Minute

type revisionsRead struct {
	digest store.RevisionsDigestRow
	at     time.Time
	told   *workerv1.Revisions
}

// NudgeRevisions wakes agent sessions across replicas once q commits (or now
// if q is not a transaction) so they check for revised sidecar configurations.
func (s *Workspaces) NudgeRevisions(q db.DBTX) {
	publish := func(context.Context) { s.workers.NudgeRevisions() }
	if s.d.Bus != nil {
		publish = s.d.Bus.PublishAfter(workers.RevisionsTopic)
	}
	if tx, ok := q.(*db.Tx); ok {
		tx.OnCommit(publish)
		return
	}
	publish(context.Background())
}

func (s *Workspaces) nudgeSidecars(context.Context, events.Event) error {
	s.NudgeRevisions(nil)
	return nil
}
