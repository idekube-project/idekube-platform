// Package cluster runs workspaces as the nodes of one
// cluster: started, stopped and deleted together, scheduled all at once or
// not at all, and reaching each other by name and over ssh.
package cluster

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"embed"
	"encoding/pem"
	"fmt"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/cluster/store"
	"github.com/idekube-project/idekube-platform/backend/modules/network"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/variable"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

const Name = "cluster"

type Settings struct {
	MaxSize       int32 `json:"max_size" minimum:"2" maximum:"64" doc:"The most nodes a cluster may have."`
	StartTimeoutS int32 `json:"start_timeout_s" unit:"seconds" minimum:"60" doc:"How long every node of a cluster may take to run; past that, the cluster is stopped whole."`
}

var Section = settings.New(Name, "Clusters", func() Settings { return Settings{MaxSize: 16, StartTimeoutS: 300} })

//go:embed migrations/*.sql
var migrations embed.FS

// Node is what a workspace tells of the cluster it is a node of.
type Node struct {
	ClusterID   string `json:"cluster_id"`
	ClusterName string `json:"cluster_name"`
	Rank        int32  `json:"rank" doc:"Its place among the nodes, from 0; it is named node-<rank> on the others."`
}

type Clusters struct {
	d          *module.Deps
	teams      *team.Teams
	workspaces *workspace.Workspaces
	network    *network.Network
	variables  *variable.Variables
}

func New(d *module.Deps, teams *team.Teams, workspaces *workspace.Workspaces, net *network.Network, variables *variable.Variables) *module.Module {
	c := &Clusters{d: d, teams: teams, workspaces: workspaces, network: net, variables: variables}
	net.Peers(c.peers)
	workspaces.Contribute(workspace.Extend(
		workspace.Contribution{Plugin: Name, Spec: c.spec, Sidecar: c.sidecar, Manages: c.manages},
		workspace.Extension[struct{}, Node]{
			Key: Name,
			Admit: func(_ context.Context, _ *db.Tx, _ *workspace.Admission, asked *struct{}) error {
				if asked == nil {
					return nil
				}
				return apierr.Invalid("clusters must be created from the Clusters page")
			},
			Output: c.nodesOf,
		}))
	return &module.Module{
		Name:       Name,
		Actions:    []string{"cluster.create", "cluster.update", "cluster.start", "cluster.stop", "cluster.delete"},
		Events:     []string{"cluster.unschedulable"},
		Notices:    notices,
		Handlers:   []events.Handler{{On: "workspace.stop", Run: c.onWorkspaceStop}},
		Migrations: module.Migrations(migrations),
		Routes:     func(a *api.API) { c.routes(a); c.alikeRoutes(a) },
		Settings:   []settings.Entry{Section},
		Jobs:       []jobs.Kind{{Name: "cluster.watch", Every: time.Minute, Run: c.watch}},
		Reseal:     c.reseal,
	}
}

const resealMaxRetries = 5

func (c *Clusters) reseal(ctx context.Context, tx *db.Tx) (int, error) {
	q := store.New(tx)
	rows, err := q.ListClustersForReseal(ctx)
	if err != nil {
		return 0, err
	}
	updated := 0
	for _, row := range rows {
		cur := row.SshKey
		done := false
		for range resealMaxRetries {
			sealed, changed, err := c.d.Signer.Reseal(cur)
			if err != nil {
				return updated, err
			}
			if !changed {
				done = true
				break
			}
			n, err := q.UpdateClusterSSHKey(ctx, store.UpdateClusterSSHKeyParams{
				ID: row.ID, SshKey: sealed, OldSshKey: cur,
			})
			if err != nil {
				return updated, err
			}
			if n > 0 {
				updated++
				done = true
				break
			}
			// Row was concurrently deleted or rotated; reload and retry only if still stale.
			fresh, err := q.GetClusterSSHKey(ctx, row.ID)
			if db.IsNotFound(err) {
				done = true
				break
			}
			if err != nil {
				return updated, err
			}
			if !c.d.Signer.Stale(fresh) {
				done = true
				break
			}
			cur = fresh
		}
		if !done {
			return updated, fmt.Errorf("reseal cluster %s: exceeded %d concurrent update retries", row.ID, resealMaxRetries)
		}
	}
	return updated, nil
}

type membershipMemoKey string

type membershipResult struct {
	row store.MembershipOfRow
	ok  bool
}

// membership is the cluster a workspace is a node of, if any. Within one
// reconcile call (workspace.WithMemo), peers and spec share a single primary read.
func membership(ctx context.Context, q db.DBTX, id string) (store.MembershipOfRow, bool, error) {
	res, err := workspace.MemoLoad(ctx, membershipMemoKey(id), func() (membershipResult, error) {
		rows, err := store.New(q).MembershipOf(ctx, []string{id})
		if err != nil || len(rows) == 0 {
			return membershipResult{}, err
		}
		return membershipResult{row: rows[0], ok: true}, nil
	})
	return res.row, res.ok, err
}

// peers are the workspaces a node reaches on every port: those of its cluster.
func (c *Clusters) peers(ctx context.Context, q db.DBTX, ws workspace.Seen) ([]string, error) {
	m, _, err := membership(ctx, q, ws.ID)
	return m.Nodes, err
}

// spec makes a node one of its cluster's gang. What changes as the cluster
// grows or shrinks is not in it, lest every node restart: its sidecar tells
// that.
func (c *Clusters) spec(ctx context.Context, q db.DBTX, ws workspace.Seen, spec *workerv1.WorkspaceSpec) error {
	m, ok, err := membership(ctx, q, ws.ID)
	if err != nil || !ok {
		return err
	}
	spec.Gang = &workerv1.Gang{Name: m.ClusterID, Size: uint32(len(m.Nodes)), Rank: uint32(m.Rank)}
	if spec.Env == nil {
		spec.Env = map[string]string{}
	}
	spec.Env["IDEKUBE_CLUSTER_ID"] = m.ClusterID
	spec.Env["IDEKUBE_CLUSTER_RANK"] = strconv.Itoa(int(m.Rank))
	return nil
}

// sidecar gives a node the cluster's key, which every node accepts, the
// other nodes as node-<rank>, and how many there are now.
func (c *Clusters) sidecar(ctx context.Context, q db.DBTX, ws workspace.Seen, cfg *workerv1.SidecarConfig) error {
	m, ok, err := membership(ctx, q, ws.ID)
	if err != nil || !ok {
		return err
	}
	hosts := make([]string, len(m.Nodes))
	for i, id := range m.Nodes {
		hosts[i] = worker.MemberHost(id)
	}
	// Login shells and ssh sessions start without the container's
	// variables: they read all of them here.
	cfg.Env["IDEKUBE_CLUSTER_ID"] = m.ClusterID
	cfg.Env["IDEKUBE_CLUSTER_RANK"] = strconv.Itoa(int(m.Rank))
	cfg.Env["IDEKUBE_CLUSTER_SIZE"] = strconv.Itoa(len(m.Nodes))
	cfg.Env["IDEKUBE_CLUSTER_NODES"] = strings.Join(hosts, ",")
	key, err := c.d.Signer.Open(m.SshKey)
	if err != nil {
		return err
	}
	cfg.AuthorizedKeys = strings.TrimLeft(strings.TrimRight(cfg.AuthorizedKeys, "\n")+"\n"+m.SshPublic+"\n", "\n")
	client := &workerv1.SshClient{Identity: string(key)}
	for rank, id := range m.Nodes {
		client.Hosts = append(client.Hosts, &workerv1.SshHost{Alias: fmt.Sprintf("node-%d", rank), Hostname: worker.MemberHost(id)})
	}
	cfg.Ssh = client
	return nil
}

// manages keeps nodes from being changed alone, lest they come apart: their
// cluster is.
func (c *Clusters) manages(ctx context.Context, q db.DBTX, ids []string) (map[string]workspace.Manager, error) {
	rows, err := store.New(q).MembershipOf(ctx, ids)
	out := make(map[string]workspace.Manager, len(rows))
	for _, r := range rows {
		out[r.WorkspaceID] = workspace.Manager{Kind: Name, ID: r.ClusterID, Name: r.ClusterName}
	}
	return out, err
}

func (c *Clusters) nodesOf(ctx context.Context, q db.DBTX, ids []string) (map[string]Node, error) {
	rows, err := store.New(q).MembershipOf(ctx, ids)
	out := make(map[string]Node, len(rows))
	for _, r := range rows {
		out[r.WorkspaceID] = Node{ClusterID: r.ClusterID, ClusterName: r.ClusterName, Rank: r.Rank}
	}
	return out, err
}

// keyPair is a new ssh key of a cluster: the private key sealed, and the
// public one as a line of authorized_keys.
func (c *Clusters) keyPair(id string) (sealed []byte, public string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	block, err := ssh.MarshalPrivateKey(priv, "idekube-cluster-"+id)
	if err != nil {
		return nil, "", err
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, "", err
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) + " idekube-cluster-" + id
	return c.d.Signer.Seal(pem.EncodeToMemory(block)), line, nil
}
