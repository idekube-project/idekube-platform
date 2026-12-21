package worker

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/worker/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

type Inventory struct {
	CPUm              int64                       `json:"cpu_m"`
	MemoryMB          int64                       `json:"memory_mb"`
	Accelerators      map[string]int64            `json:"accelerators" doc:"Devices per accelerator class."`
	StorageClasses    []string                    `json:"storage_classes"`
	FixedClasses      []string                    `json:"fixed_storage_classes" doc:"Those of its storage classes that do not let a volume grow."`
	RuntimeClasses    []string                    `json:"runtime_classes"`
	NetworkPolicies   *NetworkCheck               `json:"network_policies,omitempty" doc:"Absent until an agent of the worker has checked."`
	LargestCPUm       int64                       `json:"largest_cpu_m" doc:"What the largest node workspaces may run on can allocate."`
	LargestMemoryMB   int64                       `json:"largest_memory_mb"`
	ExtendedResources map[string]int64            `json:"extended_resources,omitempty" doc:"Allocatable Kubernetes extended resources referenced by accelerator classes, counted once per node."`
	ResourcePools     map[string]map[string]int64 `json:"resource_pools,omitempty" doc:"Allocatable extended resources partitioned by canonical node selector and tolerations pool."`
	ReportedAt        time.Time                   `json:"reported_at" doc:"When an agent took it."`
}

// NetworkCheck is whether a worker's cluster enforces NetworkPolicy, as one
// of its agents last tried.
type NetworkCheck struct {
	State     string    `json:"state" enum:"enforced,unenforced,unknown"`
	Message   string    `json:"message" doc:"Why the check could not tell."`
	CheckedAt time.Time `json:"checked_at"`
}

// InventoryOf reads a worker's inventory as it is kept: empty until an
// agent reported one.
func InventoryOf(raw json.RawMessage) (Inventory, error) {
	inv := Inventory{Accelerators: map[string]int64{}, StorageClasses: []string{}, FixedClasses: []string{}, RuntimeClasses: []string{}}
	if len(raw) == 0 {
		return inv, nil
	}
	err := json.Unmarshal(raw, &inv)
	return inv, err
}

// inventoryOf is what an agent reports, as it is kept and shown.
func inventoryOf(in *workerv1.Inventory) Inventory {
	out := Inventory{
		CPUm: int64(in.CpuM), MemoryMB: int64(in.MemoryMb), Accelerators: map[string]int64{},
		LargestCPUm: int64(in.LargestCpuM), LargestMemoryMB: int64(in.LargestMemoryMb),
		StorageClasses: append([]string{}, in.StorageClasses...), RuntimeClasses: append([]string{}, in.RuntimeClasses...),
		FixedClasses: append([]string{}, in.FixedStorageClasses...),
		// Agents of earlier releases do not say.
		ReportedAt: time.Unix(0, cmp.Or(in.ReportedAt, time.Now().UnixNano())).UTC(),
	}
	for class, n := range in.Accelerators {
		out.Accelerators[class] = int64(n)
	}
	if len(in.ExtendedResources) > 0 {
		out.ExtendedResources = make(map[string]int64, len(in.ExtendedResources))
		for res, n := range in.ExtendedResources {
			out.ExtendedResources[res] = int64(min(n, math.MaxInt64))
		}
	}
	if len(in.ResourcePools) > 0 {
		out.ResourcePools = make(map[string]map[string]int64, len(in.ResourcePools))
		for _, pool := range in.ResourcePools {
			if pool == nil || len(pool.Resources) == 0 {
				continue
			}
			m := make(map[string]int64, len(pool.Resources))
			for res, n := range pool.Resources {
				m[res] = int64(min(n, math.MaxInt64))
			}
			out.ResourcePools[pool.Selector] = m
		}
	}
	if check := in.NetworkPolicies; check != nil {
		out.NetworkPolicies = &NetworkCheck{State: check.State, Message: check.Message, CheckedAt: time.Unix(check.CheckedAt, 0).UTC()}
	}
	return out
}

type WorkerOut struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Title string    `json:"title"`
	State string    `json:"state" enum:"active,cordoned,maintenance,draining"`
	// Why the control plane put the worker in maintenance; empty when an
	// administrator did, or it is not.
	MaintenanceReason string         `json:"maintenance_reason" doc:"Why the control plane put the worker in maintenance; empty when an administrator did."`
	Drain             *DrainStatus   `json:"drain,omitempty" doc:"Progress or result of draining the worker; absent when never drained."`
	Weight            int32          `json:"weight"`
	TokenPrefix       string         `json:"token_prefix"`
	Overrides         map[string]any `json:"overrides" doc:"Top-level fields that replace those of the worker settings."`
	InstallConfig     InstallConfig  `json:"install_config" doc:"Saved non-secret deployment configuration used to render install and upgrade artifacts."`
	// Its token is the deployment's: rotate it by redeploying.
	Bootstrapped bool              `json:"bootstrapped" doc:"Its token is set by the deployment, which is where it is rotated."`
	Domain       string            `json:"domain" doc:"Workspaces are served on <id>.<domain>, as its agents report."`
	Scheme       string            `json:"scheme"`
	AgentVersion string            `json:"agent_version"`
	Inventory    Inventory         `json:"inventory"`
	Capacity     EffectiveCapacity `json:"capacity" doc:"Effective logical capacity of the worker after applying configured capacity limits to its cluster's reported inventory."`
	SeenAt       *time.Time        `json:"seen_at"`
	Online       bool              `json:"online"`
	Workspaces   int64             `json:"workspaces"`
	Running      int64             `json:"running"`
	Volumes      int64             `json:"volumes"`
	// The limits of what is meant to run, and what they may add up to: the
	// effective capacity times the worker's overcommit (plus storage cap).
	Allocated   Amounts    `json:"allocated" doc:"The limits of the workspaces meant to run and storage placed on this worker, added up."`
	Allocatable Amounts    `json:"allocatable" doc:"What those limits may add up to: effective capacity times the worker's overcommit, plus any configured storage limit."`
	Agents      []AgentOut `json:"agents" doc:"The worker's agents, one per instance: those connected and those of the last hour."`
	Shortfall   string     `json:"shortfall" doc:"What its cluster lacks for what is meant to run on it, as its inventory last said; empty when nothing."`
	Strangers   []Stranger `json:"strangers" doc:"What its cluster holds that agents of other workers, or of another release of its chart, made; left alone."`
	CreatedAt   time.Time  `json:"created_at"`
}

// Stranger is what a worker's cluster holds that another worker's agents
// made, or this one's under another release of its chart.
type Stranger struct {
	WorkerID string `json:"worker_id"`
	Name     string `json:"name" doc:"The worker's name, when it is one of this installation."`
	Objects  int64  `json:"objects" doc:"Its workspaces' StatefulSets and its volumes' claims."`
}

// Amounts is CPU, memory and storage.
type Amounts struct {
	CPUm      int64 `json:"cpu_m"`
	MemoryMB  int64 `json:"memory_mb"`
	StorageMB int64 `json:"storage_mb"`
}

// EffectiveCapacity is a worker's usable capacity after applying configured
// logical capacity limits to the cluster's reported inventory.
type EffectiveCapacity struct {
	CPUm         int64            `json:"cpu_m"`
	MemoryMB     int64            `json:"memory_mb"`
	StorageMB    int64            `json:"storage_mb"`
	Accelerators map[string]int64 `json:"accelerators"`
	Capped       bool             `json:"capped" doc:"Whether any logical capacity limit is configured on this worker."`
}

// AgentOut is an agent of a worker, as its links went.
type AgentOut struct {
	Instance       string     `json:"instance" doc:"Which agent it is, e.g. its pod's UID."`
	Version        string     `json:"version"`
	Protocol       int32      `json:"protocol"`
	Features       []string   `json:"features" doc:"What it does besides applying resources, each at a version, e.g. gang.v1."`
	Connected      bool       `json:"connected"`
	Replica        string     `json:"replica" doc:"The replica of the control plane that holds its link."`
	ConnectedAt    *time.Time `json:"connected_at"`
	SeenAt         *time.Time `json:"seen_at"`
	DisconnectedAt *time.Time `json:"disconnected_at"`
	LastError      string     `json:"last_error" doc:"Why it was last refused, e.g. a protocol this release does not speak."`
	Maintenance    string     `json:"maintenance" doc:"Why it holds its cluster as it is, applying and removing nothing; empty when it does not."`
	Unready        string     `json:"unready" doc:"Why it does not serve workspaces, as it last said; empty when it does."`
	Leading        bool       `json:"leading" doc:"It leads the worker's agents in its cluster: it alone reports the inventory, configures sidecars and removes orphans."`
	Leaving        bool       `json:"leaving" doc:"It is stopping, e.g. replaced by a rollout: it serves a little longer and is sent no command another agent can take."`
	SyncedAt       *time.Time `json:"synced_at" doc:"When it last told all its cluster holds."`
	LastErrorAt    *time.Time `json:"last_error_at"`
}

func (w *Workers) out(row listed) (WorkerOut, error) {
	o := WorkerOut{
		ID: row.Worker.ID, Name: row.Worker.Name, Title: row.Worker.Title, State: row.Worker.State,
		Weight: row.Worker.Weight, TokenPrefix: row.Worker.TokenPrefix, Bootstrapped: w.bootstrapped(row.Worker),
		MaintenanceReason: row.Worker.MaintenanceReason, Shortfall: row.Worker.Shortfall,
		Domain: row.Worker.Domain, Scheme: row.Worker.Scheme, AgentVersion: row.Worker.AgentVersion,
		SeenAt: row.Worker.SeenAt, Online: row.Online, Workspaces: row.workspaces, Running: row.running,
		Volumes: row.volumes, CreatedAt: row.Worker.CreatedAt, Overrides: map[string]any{}, Agents: []AgentOut{},
	}
	for _, a := range row.agents {
		o.Agents = append(o.Agents, AgentOut{
			Instance: a.WorkerAgent.Instance, Version: a.WorkerAgent.Version, Protocol: a.WorkerAgent.Protocol,
			Features:  a.WorkerAgent.Features,
			Connected: a.Connected, Replica: a.WorkerAgent.Replica, ConnectedAt: a.WorkerAgent.ConnectedAt,
			SeenAt: a.WorkerAgent.SeenAt, DisconnectedAt: a.WorkerAgent.DisconnectedAt,
			LastError: a.WorkerAgent.LastError, LastErrorAt: a.WorkerAgent.LastErrorAt, Maintenance: a.WorkerAgent.Maintenance,
			Unready: a.WorkerAgent.Unready, SyncedAt: a.WorkerAgent.SyncedAt, Leading: a.WorkerAgent.Leads, Leaving: a.WorkerAgent.Leaving,
		})
	}
	if err := json.Unmarshal(row.Worker.Overrides, &o.Overrides); err != nil {
		return o, err
	}
	var err error
	if o.InstallConfig, err = InstallConfigOf(row.Worker.InstallConfig); err != nil {
		return o, err
	}
	if err := json.Unmarshal(row.Worker.Strangers, &o.Strangers); err != nil {
		return o, err
	}
	if o.Drain, err = drainStatusOf(row.Worker.DrainStatus); err != nil {
		return o, err
	}
	if o.Inventory, err = InventoryOf(row.Worker.Inventory); err != nil {
		return o, err
	}
	cfg, err := w.Effective(row.Worker.Overrides)
	b := effectiveCapacity(cfg, o.Inventory, false)
	o.Capacity = b.summary(cfg)
	o.Allocated = Amounts{CPUm: row.load.CPUm, MemoryMB: row.load.MemoryMB, StorageMB: row.storageMB}
	o.Allocatable = Amounts{
		CPUm:      int64(float64(b.cpu.Limit) * cfg.CPUOvercommit),
		MemoryMB:  int64(float64(b.memory.Limit) * cfg.MemoryOvercommit),
		StorageMB: b.storage.Limit,
	}
	return o, err
}

type WorkerCreate struct {
	Name          string         `json:"name" pattern:"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" maxLength:"63" patternDescription:"lower-case letters, digits and dashes, starting and ending with a letter or digit"`
	Title         string         `json:"title" required:"false" maxLength:"128"`
	InstallConfig *InstallConfig `json:"install_config,omitempty" required:"false" doc:"Optional non-secret deployment configuration to persist and render install artifacts with."`
}

type WorkerCreated struct {
	Worker WorkerOut `json:"worker"`
	// Shown once: the agents of the worker connect with it.
	Token     string                 `json:"token" doc:"Shown once: the worker's agents connect with it."`
	Artifacts WorkerInstallArtifacts `json:"artifacts" doc:"Rendered Helm command, values.yaml, and kubectl manifest embedding the new token."`
}

type WorkerUpdate struct {
	Title         *string         `json:"title,omitempty" nullable:"true" maxLength:"128"`
	State         *string         `json:"state,omitempty" nullable:"true" enum:"active,cordoned,maintenance" doc:"A worker in maintenance leaves it by being resumed."`
	Weight        *int32          `json:"weight,omitempty" nullable:"true" minimum:"1" maximum:"1000"`
	Overrides     *map[string]any `json:"overrides,omitempty" nullable:"true" doc:"Replaces every override; {} inherits all the worker settings."`
	InstallConfig *InstallConfig  `json:"install_config,omitempty" required:"false" doc:"Replaces the saved non-secret deployment configuration."`
}

type WorkerInstallRequest struct {
	InstallConfig *InstallConfig `json:"install_config,omitempty" required:"false" doc:"Deployment configuration to render; when omitted, uses the worker's saved install_config."`
	Save          bool           `json:"save,omitempty" required:"false" doc:"When true and install_config is provided, persists install_config on the worker in the same transaction."`
	Token         string         `json:"token,omitempty" required:"false" maxLength:"256" doc:"Optional worker token to embed in the rendered output; never stored or logged. Defaults to existing_secret or <YOUR_TOKEN>."`
}

type WorkerInstallPreview struct {
	Name          string        `json:"name,omitempty" required:"false" pattern:"^$|^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" maxLength:"63" doc:"Planned worker name; defaults to 'worker' when omitted."`
	InstallConfig InstallConfig `json:"install_config" required:"false" doc:"Draft deployment configuration to preview."`
}

type WorkerResume struct {
	State *string `json:"state,omitempty" nullable:"true" enum:"active,cordoned" doc:"Scheduling state after resuming; defaults to active."`
}

func resolveResumeState(in *WorkerResume) (string, error) {
	if in == nil || in.State == nil {
		return "active", nil
	}
	switch *in.State {
	case "active", "cordoned":
		return *in.State, nil
	default:
		return "", apierr.Invalid("resume state must be 'active' or 'cordoned'")
	}
}

type WorkerPath struct {
	WorkerID uuid.UUID `path:"worker_id"`
}

type SettingsOut struct {
	Schema   settings.Doc `json:"schema" doc:"JSON schema of the worker settings."`
	Defaults settings.Doc `json:"defaults" doc:"The settings every worker inherits."`
}

type TokenOut struct {
	Token     string                 `json:"token" doc:"Shown once."`
	Artifacts WorkerInstallArtifacts `json:"artifacts" doc:"Rendered Helm upgrade command, values.yaml, and kubectl manifest embedding the rotated token."`
}

type RotateCAOut struct {
	Workspaces int `json:"workspaces" doc:"Workspaces queued for staggered sidecar certificate rollover."`
}

// LocationAccelerator is a device class a worker offers, with its cluster capacity.
type LocationAccelerator struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty" doc:"Optional human-readable tier description."`
	Total       int64  `json:"total" doc:"Devices of this class on the worker's nodes, as last reported."`
	Available   int64  `json:"available" doc:"Devices not held by workspaces meant to run."`
	Known       bool   `json:"known" doc:"Whether an agent of the worker has reported its inventory."`
}

// Location is a worker as those who place workspaces and volumes see it.
type Location struct {
	ID                 uuid.UUID             `json:"id"`
	Name               string                `json:"name"`
	Title              string                `json:"title"`
	Online             bool                  `json:"online"`
	Accepting          bool                  `json:"accepting" doc:"Whether it takes new workspaces and volumes; a cordoned one does not."`
	Accelerators       []string              `json:"accelerators" doc:"Device classes it offers."`
	AcceleratorDetails []LocationAccelerator `json:"accelerator_details" doc:"Device classes it offers, with their capacity."`
	VolumeClasses      []string              `json:"volume_classes" doc:"Volume classes it offers."`
}

// listed is a worker with what it holds.
type listed struct {
	store.ListWorkersRow
	workspaces, running, volumes, storageMB int64
	agents                                  []store.ListAgentsRow
	load                                    Load
}

func (w *Workers) list(ctx context.Context, tx *db.Tx) ([]listed, error) {
	rows, err := store.New(tx).ListWorkers(ctx)
	if err != nil {
		return nil, err
	}
	loads, err := w.loads(ctx, tx)
	if err != nil {
		return nil, err
	}
	agents, err := store.New(tx).ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	byWorker := make(map[uuid.UUID][]store.ListAgentsRow, len(rows))
	for _, a := range agents {
		byWorker[a.WorkerAgent.WorkerID] = append(byWorker[a.WorkerAgent.WorkerID], a)
	}
	out := make([]listed, len(rows))
	for i, row := range rows {
		ws := loads[worker.Workspace][row.Worker.ID]
		vols := loads[worker.Volume][row.Worker.ID]
		out[i] = listed{ListWorkersRow: row, workspaces: ws.Count, running: ws.Running, load: ws,
			volumes: vols.Count, storageMB: vols.StorageMB, agents: byWorker[row.Worker.ID]}
	}
	return out, nil
}

func (w *Workers) find(ctx context.Context, tx *db.Tx, id uuid.UUID) (listed, error) {
	q := store.New(tx)
	row, err := q.FindWorker(ctx, id)
	if db.IsNotFound(err) {
		return listed{}, apierr.NotFound("not_found", "worker not found")
	}
	if err != nil {
		return listed{}, err
	}
	loads, err := w.loadsOf(ctx, tx, id)
	if err != nil {
		return listed{}, err
	}
	agentRows, err := q.ListWorkerAgents(ctx, id)
	if err != nil {
		return listed{}, err
	}
	agents := make([]store.ListAgentsRow, len(agentRows))
	for i, a := range agentRows {
		agents[i] = store.ListAgentsRow(a)
	}
	ws := loads[worker.Workspace]
	vols := loads[worker.Volume]
	return listed{
		ListWorkersRow: store.ListWorkersRow(row), workspaces: ws.Count, running: ws.Running,
		volumes: vols.Count, storageMB: vols.StorageMB, agents: agents, load: ws,
	}, nil
}

// LogLine is a line an agent of the worker logged, the latest first.
type LogLine struct {
	Instance string    `json:"instance"`
	At       time.Time `json:"at"`
	Level    string    `json:"level"`
	Message  string    `json:"message"`
}

// tokenOverlap is how long a rotated token keeps working.
const tokenOverlap = time.Hour

func newToken() (string, []byte, string) {
	token := TokenPrefix + security.Token(32)
	return token, security.Digest(token), prefix(token)
}

func (w *Workers) routes(a *api.API) {
	w.api.Store(a)
	a.Mux.HandleFunc("GET /v1/workers/connect", w.connect)
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "Workers") }

	api.Register(a, op(http.MethodGet, "/v1/workers", "list_workers"), api.Require(Read),
		func(ctx context.Context, r *api.Request, in *struct {
			Q string `query:"q" maxLength:"64" doc:"Part of the worker's name or title."`
		},
		) (*api.Body[[]WorkerOut], error) {
			rows, err := w.list(ctx, r.Tx)
			if err != nil {
				return nil, err
			}
			q := strings.ToLower(strings.TrimSpace(in.Q))
			out := make([]WorkerOut, 0, len(rows))
			for _, row := range rows {
				if q != "" && !strings.Contains(strings.ToLower(row.Worker.Name+"\n"+row.Worker.Title), q) {
					continue
				}
				o, err := w.out(row)
				if err != nil {
					return nil, err
				}
				out = append(out, o)
			}
			return api.Reply(out), nil
		})

	api.Register(a, op(http.MethodGet, "/v1/workers/locations", "list_locations"),
		api.Scoped("workspaces:read", "clusters:read", "volumes:read",
			"workspace:read", "workspace:maintain", "workspace:manage",
			"storage:read", "storage:maintain", "storage:manage", Read),
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]Location], error) {
			rows, err := store.New(r.Tx).ListWorkers(ctx)
			if err != nil {
				return nil, err
			}
			loads, _, err := w.placementLoads(ctx, r.Tx)
			if err != nil {
				return nil, err
			}
			out := make([]Location, 0, len(rows))
			for _, row := range rows {
				cfg, err := w.Effective(row.Worker.Overrides)
				if err != nil {
					return nil, err
				}
				inv, err := InventoryOf(row.Worker.Inventory)
				if err != nil {
					return nil, err
				}
				b := effectiveCapacity(cfg, inv, false)
				running := loads[worker.Workspace][row.Worker.ID]
				location := Location{
					ID: row.Worker.ID, Name: row.Worker.Name, Title: cmp.Or(row.Worker.Title, row.Worker.Name),
					Online: row.Online, Accepting: row.Worker.State == "active",
					Accelerators: []string{}, AcceleratorDetails: []LocationAccelerator{}, VolumeClasses: []string{},
				}
				for _, class := range cfg.Accelerators {
					location.Accelerators = append(location.Accelerators, class.Name)
					location.AcceleratorDetails = append(location.AcceleratorDetails, LocationAccelerator{
						Name:        class.Name,
						Title:       cmp.Or(class.Title, class.Name),
						Description: class.Description,
						Total:       b.classCap(class.Name),
						Available:   b.availableForClass(cfg, running, class.Name),
						Known:       b.classKnown(class.Name),
					})
				}
				for _, class := range cfg.VolumeClasses {
					location.VolumeClasses = append(location.VolumeClasses, class.Name)
				}
				out = append(out, location)
			}
			return api.Reply(out), nil
		})

	api.Register(a, op(http.MethodGet, "/v1/workers/settings", "get_worker_settings"), api.Require(Read),
		func(_ context.Context, _ *api.Request, _ *struct{}) (*api.Body[SettingsOut], error) {
			raw, err := json.Marshal(Defaults.Of(w.d.Settings))
			if err != nil {
				return nil, err
			}
			defaults := settings.Doc{}
			return api.Reply(SettingsOut{Schema: Defaults.Schema(), Defaults: defaults}), json.Unmarshal(raw, &defaults)
		})

	api.Register(a, api.Created(op(http.MethodPost, "/v1/workers", "create_worker")), api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *struct{ Body WorkerCreate }) (*api.Body[WorkerCreated], error) {
			var cfg InstallConfig
			if in.Body.InstallConfig != nil {
				var err error
				cfg, err = in.Body.InstallConfig.ValidateAndNormalize()
				if err != nil {
					return nil, err
				}
			}
			rawCfg, err := json.Marshal(cfg)
			if err != nil {
				return nil, err
			}
			token, digest, shown := newToken()
			artifacts, err := w.renderInstall(in.Body.Name, cfg, token)
			if err != nil {
				return nil, err
			}
			row, err := store.New(r.Tx).CreateWorker(ctx, store.CreateWorkerParams{
				Name: in.Body.Name, Title: in.Body.Title, TokenDigest: digest, TokenPrefix: shown, InstallConfig: rawCfg,
			})
			if db.IsUniqueViolation(err) {
				return nil, apierr.Conflict("name_taken", "a worker named '%s' exists", in.Body.Name)
			}
			if err != nil {
				return nil, err
			}
			created, err := w.find(ctx, r.Tx, row.ID)
			if err != nil {
				return nil, err
			}
			if err := w.d.Audit.Record(ctx, r.Tx, r.Actor, "worker.create", row.ID.String(), audit.Detail{"name": row.Name}); err != nil {
				return nil, err
			}
			described, err := w.out(created)
			return api.Reply(WorkerCreated{Worker: described, Token: token, Artifacts: artifacts}), err
		})

	previewInstall := op(http.MethodPost, "/v1/workers/install/preview", "preview_worker_install")
	previewInstall.Description = "Render Helm command, values.yaml, and kubectl manifest for a draft worker enrollment configuration without creating a worker."
	api.Register(a, previewInstall, api.Require(Manage),
		func(_ context.Context, _ *api.Request, in *struct{ Body *WorkerInstallPreview }) (*api.Body[WorkerInstallArtifacts], error) {
			var name string
			var cfg InstallConfig
			if in.Body != nil {
				name = in.Body.Name
				cfg = in.Body.InstallConfig
			}
			artifacts, err := w.renderInstall(name, cfg, "")
			return api.Reply(artifacts), err
		})

	api.Register(a, op(http.MethodGet, "/v1/workers/{worker_id}", "get_worker"), api.Require(Read),
		func(ctx context.Context, r *api.Request, in *WorkerPath) (*api.Body[WorkerOut], error) {
			row, err := w.find(ctx, r.Tx, in.WorkerID)
			if err != nil {
				return nil, err
			}
			described, err := w.out(row)
			return api.Reply(described), err
		})

	api.Register(a, op(http.MethodPatch, "/v1/workers/{worker_id}", "update_worker"), api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			WorkerPath
			Body WorkerUpdate
		},
		) (*api.Body[WorkerOut], error) {
			q := store.New(r.Tx)
			row, err := q.LockWorker(ctx, in.WorkerID)
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "worker not found")
			}
			if err != nil {
				return nil, err
			}
			params := store.UpdateWorkerParams{
				ID: row.ID, Title: row.Title, State: row.State, Weight: row.Weight, Overrides: row.Overrides,
				InstallConfig: row.InstallConfig,
			}
			fields := []string{}
			if in.Body.Title != nil {
				params.Title, fields = *in.Body.Title, append(fields, "title")
			}
			if in.Body.State != nil {
				if err := ClassifyWorker(row.State, row.MaintenanceReason).CheckPatchState(WorkerState(*in.Body.State)); err != nil {
					return nil, err
				}
				params.State, fields = *in.Body.State, append(fields, "state")
			}
			if in.Body.Weight != nil {
				params.Weight, fields = *in.Body.Weight, append(fields, "weight")
			}
			var oldEndpoint string
			var newCfg *worker.Config
			if in.Body.Overrides != nil {
				if prevCfg, err := w.Effective(row.Overrides); err == nil {
					oldEndpoint = prevCfg.ObjectStorageEndpoint
				}
				raw, err := json.Marshal(*in.Body.Overrides)
				if err != nil {
					return nil, err
				}
				cfg, err := w.Effective(raw)
				if err != nil {
					return nil, err
				}
				newCfg = &cfg
				if oldEndpoint != "" && oldEndpoint != cfg.ObjectStorageEndpoint && w.d.Objects != nil {
					evict := oldEndpoint
					r.Tx.OnCommit(func(context.Context) { w.d.Objects.EvictEndpoint(evict) })
				}
				params.Overrides, fields = raw, append(fields, "overrides")
			}
			if in.Body.InstallConfig != nil {
				norm, err := in.Body.InstallConfig.ValidateAndNormalize()
				if err != nil {
					return nil, err
				}
				raw, err := json.Marshal(norm)
				if err != nil {
					return nil, err
				}
				params.InstallConfig, fields = raw, append(fields, "install_config")
			}
			if _, err := q.UpdateWorker(ctx, params); err != nil {
				return nil, err
			}
			if newCfg != nil {
				inv, err := InventoryOf(row.Inventory)
				if err != nil {
					return nil, err
				}
				if err := w.assessTx(ctx, r.Tx, row.ID, *newCfg, inv); err != nil {
					return nil, err
				}
			}
			r.Tx.OnCommit(w.d.Bus.PublishAfter(topic))
			updated, err := w.find(ctx, r.Tx, row.ID)
			if err != nil {
				return nil, err
			}
			if err := w.d.Audit.Record(ctx, r.Tx, r.Actor, "worker.update", row.ID.String(),
				audit.Detail{"name": row.Name, "fields": fields}); err != nil {
				return nil, err
			}
			described, err := w.out(updated)
			return api.Reply(described), err
		})

	api.Register(a, op(http.MethodGet, "/v1/workers/{worker_id}/logs", "list_worker_logs"), api.Require(Read),
		func(ctx context.Context, r *api.Request, in *struct {
			WorkerPath
			Instance string `query:"instance" doc:"Only this agent's; empty for every agent of the worker."`
			Limit    int32  `query:"limit" minimum:"1" maximum:"1000" default:"200"`
		},
		) (*api.Body[[]LogLine], error) {
			rows, err := store.New(r.Tx).ListLogs(ctx, store.ListLogsParams{WorkerID: in.WorkerID, Instance: in.Instance, Lim: in.Limit})
			if err != nil {
				return nil, err
			}
			out := make([]LogLine, len(rows))
			for i, row := range rows {
				out[i] = LogLine{Instance: row.Instance, At: row.At, Level: row.Level, Message: row.Message}
			}
			return api.Reply(out), nil
		})

	resume := op(http.MethodPost, "/v1/workers/{worker_id}/resume", "resume_worker")
	resume.Description = "Release a worker from maintenance into active or cordoned state (defaults to active)."
	api.Register(a, resume, api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			WorkerPath
			Body *WorkerResume
		},
		) (*api.Body[WorkerOut], error) {
			targetState, err := resolveResumeState(in.Body)
			if err != nil {
				return nil, err
			}
			q := store.New(r.Tx)
			row, err := q.LockWorker(ctx, in.WorkerID)
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "worker not found")
			}
			if err != nil {
				return nil, err
			}
			anyAgentHeld := false
			if agents, err := q.ListWorkerAgents(ctx, row.ID); err == nil {
				for _, a := range agents {
					if a.Connected && a.WorkerAgent.Maintenance != "" {
						anyAgentHeld = true
						break
					}
				}
			}
			if err := ClassifyWorker(row.State, row.MaintenanceReason).CheckResume(anyAgentHeld); err != nil {
				return nil, err
			}
			// The epoch moves past what this worker's agents saw of the state the
			// database had before (bounded and isolated per worker).
			advanced, err := q.AdvanceEpochPastWorkerAgent(ctx, store.AdvanceEpochPastWorkerAgentParams{
				WorkerID: row.ID,
				MaxEpoch: maxAgentEpoch,
				MaxLead:  maxAgentEpochLead,
			})
			if err != nil {
				return nil, err
			}
			restoreID := advanced.RestoreID
			if _, err := q.Resume(ctx, store.ResumeParams{ID: row.ID, State: targetState, RestoreID: &restoreID}); err != nil {
				return nil, err
			}
			r.Tx.OnCommit(func(context.Context) { w.invalidateState() })
			r.Tx.OnCommit(w.d.Bus.PublishAfter(topic))
			if err := w.d.Audit.Record(ctx, r.Tx, r.Actor, "worker.resume", row.ID.String(),
				audit.Detail{"name": row.Name, "state": targetState, "reason": row.MaintenanceReason, "epoch": advanced.Epoch}); err != nil {
				return nil, err
			}
			resumed, err := w.find(ctx, r.Tx, row.ID)
			if err != nil {
				return nil, err
			}
			described, err := w.out(resumed)
			return api.Reply(described), err
		})

	drain := op(http.MethodPost, "/v1/workers/{worker_id}/drain", "drain_worker")
	drain.Description = "Stop every running workspace on a worker in manual maintenance and archive its ready volumes to object storage."
	api.Register(a, drain, api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *WorkerPath) (*api.Body[WorkerOut], error) {
			out, err := w.startDrain(ctx, r.Tx, r.Actor, in.WorkerID)
			return api.Reply(out), err
		})

	rotateCA := op(http.MethodPost, "/v1/workers/{worker_id}/rotate-ca", "rotate_worker_ca")
	rotateCA.Description = "Rotate the worker's sidecar mTLS certificate authority while retaining the previous CA for zero-downtime rollover, staggering workspace certificate refreshes."
	api.Register(a, rotateCA, api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *WorkerPath) (*api.Body[RotateCAOut], error) {
			name, nudged, err := w.rotateCATx(ctx, r.Tx, in.WorkerID)
			if err != nil {
				return nil, err
			}
			if err := w.d.Audit.Record(ctx, r.Tx, r.Actor, "worker.rotate_ca", in.WorkerID.String(),
				audit.Detail{"name": name, "workspaces": nudged}); err != nil {
				return nil, err
			}
			return api.Reply(RotateCAOut{Workspaces: nudged}), nil
		})

	api.Register(a, op(http.MethodPost, "/v1/workers/{worker_id}/token", "rotate_worker_token"), api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			WorkerPath
			Revoke bool `query:"revoke" doc:"End the current token at once, e.g. one that leaked, rather than an hour later."`
		},
		) (*api.Body[TokenOut], error) {
			q := store.New(r.Tx)
			row, err := q.LockWorker(ctx, in.WorkerID)
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "worker not found")
			}
			if err != nil {
				return nil, err
			}
			if w.bootstrapped(row) {
				return nil, apierr.Conflict("token_deployed",
					"the deployment sets this worker's token; rotate it there and redeploy")
			}
			token, digest, shown := newToken()
			// Agents keep working with the current token for an hour, the
			// time to give them the new one.
			var until *time.Time
			if !in.Revoke {
				later := time.Now().Add(tokenOverlap)
				until = &later
			}
			if err := q.SetWorkerToken(ctx, store.SetWorkerTokenParams{
				ID: row.ID, TokenDigest: digest, TokenPrefix: shown, PreviousUntil: until,
			}); err != nil {
				return nil, err
			}
			cfg, err := installConfigForRow(row.InstallConfig, row.Domain, row.Scheme)
			if err != nil {
				return nil, err
			}
			artifacts, err := w.renderInstall(row.Name, cfg, token)
			if err != nil {
				return nil, err
			}
			r.Tx.OnCommit(w.d.Bus.PublishAfter(topic))
			err = w.d.Audit.Record(ctx, r.Tx, r.Actor, "worker.rotate_token", row.ID.String(),
				audit.Detail{"name": row.Name, "revoke": in.Revoke})
			return api.Reply(TokenOut{Token: token, Artifacts: artifacts}), err
		})

	renderInstallOp := op(http.MethodPost, "/v1/workers/{worker_id}/install", "render_worker_install")
	renderInstallOp.Description = "Render Helm command, values.yaml, and kubectl manifest for an enrolled worker, optionally saving an updated install_config."
	api.Register(a, renderInstallOp, api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			WorkerPath
			Body *WorkerInstallRequest
		},
		) (*api.Body[WorkerInstallArtifacts], error) {
			q := store.New(r.Tx)
			saveCfg := in.Body != nil && in.Body.Save && in.Body.InstallConfig != nil
			var row store.Worker
			var err error
			if saveCfg {
				row, err = q.LockWorker(ctx, in.WorkerID)
			} else {
				row, err = q.GetWorker(ctx, in.WorkerID)
			}
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "worker not found")
			}
			if err != nil {
				return nil, err
			}
			var cfg InstallConfig
			var token string
			if in.Body != nil {
				token = in.Body.Token
			}
			if in.Body != nil && in.Body.InstallConfig != nil {
				cfg, err = in.Body.InstallConfig.ValidateAndNormalize()
				if err != nil {
					return nil, err
				}
			} else {
				cfg, err = installConfigForRow(row.InstallConfig, row.Domain, row.Scheme)
				if err != nil {
					return nil, err
				}
			}
			artifacts, err := w.renderInstall(row.Name, cfg, token)
			if err != nil {
				return nil, err
			}
			if saveCfg {
				raw, err := json.Marshal(cfg)
				if err != nil {
					return nil, err
				}
				if _, err := q.SetWorkerInstallConfig(ctx, store.SetWorkerInstallConfigParams{
					ID: row.ID, InstallConfig: raw,
				}); err != nil {
					return nil, err
				}
				if err := w.d.Audit.Record(ctx, r.Tx, r.Actor, "worker.update", row.ID.String(),
					audit.Detail{"name": row.Name, "fields": []string{"install_config"}}); err != nil {
					return nil, err
				}
			}
			return api.Reply(artifacts), nil
		})

	api.Register(a, op(http.MethodGet, "/v1/workers/{worker_id}/removing", "list_worker_removing"), api.Require(Read),
		func(ctx context.Context, r *api.Request, in *WorkerPath) (*api.Body[[]Held], error) {
			if _, err := store.New(r.Tx).GetWorker(ctx, in.WorkerID); db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "worker not found")
			} else if err != nil {
				return nil, err
			}
			out := []Held{}
			for _, kind := range w.resources {
				rows, err := kind.Rows(ctx, r.Tx, in.WorkerID)
				if err != nil {
					return nil, err
				}
				for _, held := range rows {
					if held.Deleting {
						out = append(out, held)
					}
				}
			}
			return api.Reply(out), nil
		})

	api.Register(a, op(http.MethodPost, "/v1/workers/{worker_id}/forget", "forget_worker_resource"), api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			WorkerPath
			Body struct {
				Kind string `json:"kind" enum:"workspace,volume"`
				ID   string `json:"id" maxLength:"64"`
			}
		},
		) (*struct{}, error) {
			row, err := store.New(r.Tx).LockWorker(ctx, in.WorkerID)
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "worker not found")
			}
			if err != nil {
				return nil, err
			}
			if row.SeenAt != nil && time.Since(*row.SeenAt) < silentFor {
				return nil, apierr.Conflict("worker_heard",
					"the worker was heard from in the last %s: it removes what is deleted on its own", silentFor)
			}
			kind, ok := w.resource(in.Body.Kind)
			if !ok {
				return nil, apierr.Invalid("no resources of kind %s", in.Body.Kind)
			}
			rows, err := kind.Rows(ctx, r.Tx, in.WorkerID)
			if err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(rows, func(h Held) bool { return h.ID == in.Body.ID && h.Deleting }) {
				return nil, apierr.Conflict("not_deleting", "only what was deleted and waits for the worker is forgotten")
			}
			return nil, kind.Forget(ctx, r.Tx, r.Actor, in.WorkerID, in.Body.ID)
		})

	api.Register(a, op(http.MethodDelete, "/v1/workers/{worker_id}", "delete_worker"), api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			WorkerPath
			Force bool `query:"force" doc:"Also forget the workspaces and volumes on it, for a cluster that is gone. Nothing in the cluster is removed."`
		},
		) (*struct{}, error) {
			row, err := w.find(ctx, r.Tx, in.WorkerID)
			if err != nil {
				return nil, err
			}
			lockedRow, err := store.New(r.Tx).LockWorker(ctx, in.WorkerID)
			if err != nil {
				return nil, err
			}
			if err := ClassifyWorker(lockedRow.State, lockedRow.MaintenanceReason).CheckDelete(in.Force); err != nil {
				return nil, err
			}
			if !in.Force && row.workspaces+row.volumes > 0 {
				return nil, apierr.Conflict("worker_in_use",
					"the worker still has %d workspaces and %d volumes", row.workspaces, row.volumes)
			}
			for _, kind := range w.resources {
				if kind.Detach != nil {
					if err := kind.Detach(ctx, r.Tx, row.Worker.ID); err != nil {
						return nil, err
					}
				}
			}
			if in.Force {
				for _, kind := range w.resources {
					rows, err := kind.Rows(ctx, r.Tx, row.Worker.ID)
					if err != nil {
						return nil, err
					}
					for _, held := range rows {
						if err := kind.Forget(ctx, r.Tx, r.Actor, row.Worker.ID, held.ID); err != nil {
							return nil, err
						}
					}
				}
			}
			// What it is still removing references it too, until it is gone.
			err = store.New(r.Tx).DeleteWorker(ctx, row.Worker.ID)
			switch {
			case db.IsForeignKeyViolation(err):
				return nil, apierr.Conflict("worker_in_use", "the worker is still removing workspaces or volumes")
			case err != nil:
				return nil, err
			}
			var oldEndpoint string
			if cfg, err := w.Effective(row.Worker.Overrides); err == nil {
				oldEndpoint = cfg.ObjectStorageEndpoint
			}
			r.Tx.OnCommit(func(context.Context) {
				w.agents.DeleteLabelValues(row.Worker.Name)
				w.invalidatePKI(row.Worker.ID)
				w.fireDeleted(row.Worker.ID)
				if oldEndpoint != "" && w.d.Objects != nil {
					w.d.Objects.EvictEndpoint(oldEndpoint)
				}
			})
			r.Tx.OnCommit(w.d.Bus.PublishAfter(topic))
			return nil, w.d.Audit.Record(ctx, r.Tx, r.Actor, "worker.delete", row.Worker.ID.String(), audit.Detail{
				"name": row.Worker.Name, "force": in.Force, "workspaces": row.workspaces, "volumes": row.volumes,
			})
		})
}
