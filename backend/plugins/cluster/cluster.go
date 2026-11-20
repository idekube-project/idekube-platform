// Package cluster is the plugin that runs workspaces as the nodes of one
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

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace"
	"github.com/idekube-project/idekube-platform/backend/plugins/cluster/store"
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

// Clusters are run by the plugin.
type Clusters struct {
	d          *module.Deps
	teams      *team.Teams
	workspaces *workspace.Workspaces
}

func New(d *module.Deps, p *modules.Platform) *module.Module {
	c := &Clusters{d: d, teams: p.Teams, workspaces: p.Workspaces}
	p.Workspaces.Contribute(workspace.Extend(
		workspace.Contribution{Plugin: Name, Spec: c.spec, Sidecar: c.sidecar, Guard: c.guard},
		workspace.Extension[struct{}, Node]{
			Key: Name,
			Admit: func(_ context.Context, _ *db.Tx, _ *workspace.Admission, asked *struct{}) error {
				if asked == nil {
					return nil
				}
				return apierr.Invalid("extensions.%s: clusters are created as such, at /v1/clusters", Name)
			},
			Output: c.nodesOf,
		}))
	return &module.Module{
		Name:    Name,
		Actions: []string{"cluster.create", "cluster.update", "cluster.start", "cluster.stop", "cluster.delete"},
		Events:  []string{"cluster.unschedulable"},
		Plugin: &plugin.Info{
			Title:       "Clusters",
			Description: "Runs several workspaces as the nodes of one cluster, scheduled all at once or not at all, which reach each other by name and over ssh.",
			Disable:     c.disable,
		},
		Migrations: module.Migrations(migrations),
		Routes:     c.routes,
		Settings:   []settings.Entry{Section},
		Jobs:       []jobs.Kind{{Name: "cluster.watch", Every: time.Minute, Run: c.watch}},
	}
}

// disable refuses while clusters exist: without the plugin, their nodes
// would restart as workspaces of their own.
func (c *Clusters) disable(ctx context.Context, tx *db.Tx) error {
	exists, err := store.New(tx).AnyCluster(ctx)
	if err == nil && exists {
		return apierr.Conflict("cluster_exists", "delete the clusters first: their nodes would restart as workspaces of their own")
	}
	return err
}

// membership is the cluster a workspace is a node of, if any.
func membership(ctx context.Context, q db.DBTX, id string) (store.MembershipOfRow, bool, error) {
	rows, err := store.New(q).MembershipOf(ctx, []string{id})
	if err != nil || len(rows) == 0 {
		return store.MembershipOfRow{}, false, err
	}
	return rows[0], true, nil
}

// spec makes a node one of its cluster's gang, tells it about the other
// nodes, and, where the network is restricted, lets the nodes reach each
// other on every port.
func (c *Clusters) spec(ctx context.Context, q db.DBTX, ws workspace.Seen, spec *workerv1.WorkspaceSpec) error {
	m, ok, err := membership(ctx, q, ws.ID)
	if err != nil || !ok {
		return err
	}
	size := len(m.Nodes)
	spec.Gang = &workerv1.Gang{Name: m.ClusterID, Size: uint32(size), Rank: uint32(m.Rank)}
	hosts := make([]string, size)
	for i, id := range m.Nodes {
		hosts[i] = worker.MemberHost(id)
	}
	if spec.Env == nil {
		spec.Env = map[string]string{}
	}
	spec.Env["IDEKUBE_CLUSTER_ID"] = m.ClusterID
	spec.Env["IDEKUBE_CLUSTER_SIZE"] = strconv.Itoa(size)
	spec.Env["IDEKUBE_CLUSTER_RANK"] = strconv.Itoa(int(m.Rank))
	spec.Env["IDEKUBE_CLUSTER_NODES"] = strings.Join(hosts, ",")
	if spec.Network != nil {
		nodes := &workerv1.NetworkRule{Peers: []*workerv1.NetworkPeer{{
			Peer: &workerv1.NetworkPeer_Workspaces{Workspaces: &workerv1.WorkspacesPeer{Ids: m.Nodes}},
		}}}
		spec.Network.Ingress = append(spec.Network.Ingress, nodes)
		spec.Network.Egress = append(spec.Network.Egress, nodes)
	}
	return nil
}

// sidecar gives a node the cluster's key, which every node accepts, and the
// other nodes as node-<rank>.
func (c *Clusters) sidecar(ctx context.Context, q db.DBTX, ws workspace.Seen, cfg *workerv1.SidecarConfig) error {
	m, ok, err := membership(ctx, q, ws.ID)
	if err != nil || !ok {
		return err
	}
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

// guard keeps a node from being acted on alone: its cluster is.
func (c *Clusters) guard(ctx context.Context, tx *db.Tx, ws workspace.Seen, _ string) error {
	m, ok, err := membership(ctx, tx, ws.ID)
	if err != nil || !ok {
		return err
	}
	return apierr.Conflict("cluster_member", "the workspace is a node of cluster %q, with which it starts, stops, changes and goes", m.ClusterName)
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
