// Package workspace owns workspaces: what runs, for whom, with which resources,
// and who may reach it.
package workspace

import (
	"context"
	"embed"
	"fmt"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/reconcile"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/storage"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

//go:embed migrations/*.sql
var migrations embed.FS

const (
	Read     = "workspace:read"
	Maintain = "workspace:maintain"
	Manage   = "workspace:manage"
	table    = "workspaces"
)

var override = team.Override{Read: Read, Manage: Manage}

// ReadOverride returns a team.Override that lets workspace:read and
// workspace:maintain view workspaces while keeping write/open access on
// workspace:manage (returning 403 rather than 404 when a reader tries to act).
func ReadOverride(actor *authz.Principal) team.Override {
	if actor.Can(Maintain) {
		return team.Override{Read: Maintain, Manage: Manage}
	}
	return override
}

// MaintainOverride returns a team.Override that lets workspace:maintain (as
// well as workspace:manage) perform operational lifecycle actions.
func MaintainOverride(actor *authz.Principal) team.Override {
	if actor.Can(Maintain) {
		return team.Override{Read: Read, Manage: Maintain}
	}
	return override
}

type Settings struct {
	IdleTimeoutS        int32 `json:"idle_timeout_s" unit:"seconds" minimum:"0" doc:"Default idle timeout of new workspaces; 0 never stops them."`
	IdleTimeoutMaxS     int32 `json:"idle_timeout_max_s" unit:"seconds" minimum:"0" doc:"The longest a workspace may stay idle unless its team allows longer; 0 is no limit."`
	TeamIdleTimeoutMaxS int32 `json:"team_idle_timeout_max_s" unit:"seconds" minimum:"0" doc:"The longest a team's admins may let its workspaces stay idle; 0 is no limit."`
	StartTimeoutS       int32 `json:"start_timeout_s" unit:"seconds" minimum:"0" doc:"How long a workspace may take to start, e.g. waiting for room on its worker; past that it is stopped and its quota freed. 0 waits for ever."`
	BandwidthMbps       int32 `json:"bandwidth_mbps" unit:"megabits" minimum:"0" doc:"What a new workspace may send and receive each way unless it asks for less, counted against its team's quota while it runs; 0 limits none unless they ask. Its worker's network enforces it where it can."`
}

var Section = settings.New("workspaces", "Workspaces", func() Settings {
	return Settings{IdleTimeoutS: 3600, StartTimeoutS: 900}
})

// unreachableAfter is how long a worker may stay silent before what should
// run on it is no longer taken to be running.
const unreachableAfter = 5 * time.Minute

// host is where a workspace is served: under the domain of its worker, or
// nowhere when the worker serves none.
func host(id string, on store.Worker) string {
	if on.Domain == "" {
		return ""
	}
	return id + "." + on.Domain
}

// URL is where a workspace is served; nil when its worker serves no domain.
func URL(id string, on store.Worker) *string {
	if name := host(id, on); name != "" {
		served := fmt.Sprintf("%s://%s/", on.Scheme, name)
		return &served
	}
	return nil
}

type Workspaces struct {
	d          *module.Deps
	teams      *team.Teams
	volumes    *storage.Volumes
	workers    *workers.Workers
	Reconciler *reconcile.Reconciler
	api        atomic.Pointer[api.API]
	// What plugins add to workspaces.
	contributions []Contribution
	mu            sync.Mutex
	// The revisions of each worker's running workspaces as last read.
	read map[uuid.UUID]revisionsRead
	// Short-TTL relaxed-consistency cache of per-worker placement loads,
	// updated with O(1) commit deltas on local mutations and refreshed from
	// the read pool every placementCacheTTL.
	loadMu    sync.Mutex
	loadGroup singleflight.Group
	loadMap   map[uuid.UUID]workers.Load
	loadAt    time.Time
	loadGen   uint64
}

const placementCacheTTL = 5 * time.Second

func (s *Workspaces) readPool() *pgxpool.Pool {
	if a := s.api.Load(); a != nil {
		return a.ReadPool()
	}
	if s.d != nil {
		return s.d.Pool
	}
	return nil
}

func New(d *module.Deps, teams *team.Teams, volumes *storage.Volumes, fleet *workers.Workers) *Workspaces {
	w := &Workspaces{d: d, teams: teams, volumes: volumes, workers: fleet, read: map[uuid.UUID]revisionsRead{}}
	w.Reconciler = &reconcile.Reconciler{
		Table: table, Kind: "workspace", Handle: w.handle, Finalize: w.finalize, Held: fleet.Registry.Held,
		Changed: w.changed, Recorded: w.recorded,
	}
	fleet.Registry.OnAttach(func() { _ = w.Reconciler.Wake(context.Background()) })
	fleet.OnDelete(w.forgetWorker)
	fleet.Resource(workers.Resource{
		Kind: worker.Workspace,
		Nudge: func(ctx context.Context, q db.DBTX, on uuid.UUID, ids []string) error {
			if err := reconcile.Nudge(ctx, q, table, on, ids); err != nil {
				return err
			}
			return w.Reconciler.Wake(ctx)
		},
		NudgeAt: func(ctx context.Context, q db.DBTX, on uuid.UUID, ids []string, at time.Time) error {
			if len(ids) == 0 {
				return nil
			}
			if err := store.New(q).NudgeWorkspacesAt(ctx, store.NudgeWorkspacesAtParams{
				At: at, Ids: ids, WorkerID: on,
			}); err != nil {
				return err
			}
			if !at.After(time.Now().Add(time.Second)) {
				if tx, ok := q.(*db.Tx); ok && w.d != nil && w.d.Bus != nil {
					tx.OnCommit(w.d.Bus.PublishAfter(reconcile.Topic))
				} else {
					_ = w.Reconciler.Wake(ctx)
				}
			}
			return nil
		},
		Diff: w.diff,
		Version: func(ctx context.Context, q db.DBTX, on uuid.UUID) (string, error) {
			return store.New(q).VersionOn(ctx, on)
		},
		Rows: func(ctx context.Context, q db.DBTX, on uuid.UUID) ([]workers.Held, error) {
			rows, err := store.New(q).RowsOn(ctx, on)
			out := make([]workers.Held, len(rows))
			for i, r := range rows {
				out[i] = workers.Held{Kind: worker.Workspace, ID: r.ID, Name: r.Name, Deleting: r.Deleting}
			}
			return out, err
		},
		Forget:  w.forget,
		Load:    w.loads,
		LoadOne: w.loadOne,
		Drain:   w.drain,
	})
	workers.Serve(fleet, w.sidecar)
	workers.Serve(fleet, w.blob)
	fleet.Tell(w.revisions)
	d.Plugins.OnToggle(w.toggled)
	volumes.Manage(w.managers)
	return w
}

// Workspace is a row with the names of its creator and team.
type Workspace = store.GetWorkspaceRow

func (s *Workspaces) Module() *module.Module {
	return &module.Module{
		Name:       "workspace",
		Migrations: module.Migrations(migrations),
		Actions:    []string{"workspace.create", "workspace.update", "workspace.start", "workspace.stop", "workspace.restart", "workspace.delete", "workspace.forget", "workspace.require_revision", "workspace.attach", "workspace.detach", "workspace.set_idle_limits"},
		Events:     []string{"workspace.running", "workspace.failed", "workspace.unreachable"},
		Notices:    notices,
		Handlers: []events.Handler{
			{On: "volume.lost", Run: s.volumeLost},
			{On: "volume.unshared", Run: s.volumeUnshared},
			// Database triggers on ssh_keys, users.status and team_members raise
			// workspaces.config_revision; wake agent sessions so sidecars pick up
			// the change immediately rather than waiting for the fallback poll.
			{On: "user.ssh_key_add", Run: s.nudgeSidecars},
			{On: "user.ssh_key_delete", Run: s.nudgeSidecars},
			{On: "user.update", Run: s.nudgeSidecars},
			{On: "team.member_add", Run: s.nudgeSidecars},
			{On: "team.member_update", Run: s.nudgeSidecars},
			{On: "team.member_remove", Run: s.nudgeSidecars},
			{On: "team.invitation_accept", Run: s.nudgeSidecars},
		},
		Routes: s.routes,
		Public: module.Tells(func(context.Context, db.DBTX) (Public, error) {
			cfg := Section.Of(s.d.Settings)
			return Public{IdleTimeoutS: cfg.IdleTimeoutS, BandwidthMbps: cfg.BandwidthMbps}, nil
		}),
		Settings: []settings.Entry{Section},
		Permissions: []authz.Permission{
			{Name: Read, Description: "See the workspaces of every team."},
			{Name: Maintain, Description: "Start, stop and delete the workspaces of every team without opening them or changing their configuration."},
			{Name: Manage, Description: "Create, change, open and delete the workspaces of every team."},
		},
		Grants: map[string][]string{
			"admin": {Read, Maintain, Manage}, "operator": {Read, Maintain}, "monitor": {Read}, "auditor": {Read},
		},
		Reconcilers: []*reconcile.Reconciler{s.Reconciler},
		Jobs: []jobs.Kind{
			{Name: "workspace.mark_volumes_used", Every: 5 * time.Minute, Run: s.markVolumesUsed},
			{Name: "workspace.mark_unreachable", Every: time.Minute, Run: s.markUnreachable},
			{Name: "workspace.give_up_starting", Every: time.Minute, Run: s.giveUpStarting},
		},
		Usage:    usage,
		Billable: billable,
		Release:  s.release,
		Suspend:  s.suspend,
	}
}

// Public is the defaults the workspace form offers.
type Public struct {
	IdleTimeoutS int32 `json:"idle_timeout_s" unit:"seconds"`
	// 0 limits none.
	BandwidthMbps int32 `json:"bandwidth_mbps" doc:"What a new workspace may send and receive each way unless it asks for less; 0 limits none."`
}

func cloneLoad(l workers.Load) workers.Load {
	l.Devices = maps.Clone(l.Devices)
	if l.Devices == nil {
		l.Devices = map[string]int64{}
	}
	return l
}

func cloneLoadMap(src map[uuid.UUID]workers.Load) map[uuid.UUID]workers.Load {
	out := make(map[uuid.UUID]workers.Load, len(src))
	for id, l := range src {
		out[id] = cloneLoad(l)
	}
	return out
}

func fetchWorkerLoads(ctx context.Context, q db.DBTX) (map[uuid.UUID]workers.Load, error) {
	q2 := store.New(q)
	rows, err := q2.WorkerLoads(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]workers.Load, len(rows))
	for _, row := range rows {
		out[row.WorkerID] = workers.Load{
			Count: row.Workspaces, Running: row.Running, CPUm: row.CPUm, MemoryMB: row.MemoryMB, Devices: map[string]int64{},
		}
	}
	devices, err := q2.WorkerDevices(ctx)
	for _, row := range devices {
		load := out[row.WorkerID]
		if load.Devices == nil {
			load.Devices = map[string]int64{}
		}
		load.Devices[row.Accelerator] = row.Devices
		out[row.WorkerID] = load
	}
	return out, err
}

// adjustLoad applies an O(1) delta to the cached placement snapshot once tx
// commits so bursty creates/starts/stops on the same replica see exact loads
// without re-running full-table LATERAL scans on every request.
func (s *Workspaces) adjustLoad(tx *db.Tx, workerID uuid.UUID, dCount, dRunning, dCPU, dMem int64, dDevices map[string]int64) {
	if dCount == 0 && dRunning == 0 && dCPU == 0 && dMem == 0 && len(dDevices) == 0 {
		return
	}
	devs := maps.Clone(dDevices)
	apply := func(context.Context) {
		s.loadMu.Lock()
		defer s.loadMu.Unlock()
		s.loadGen++
		if s.loadAt.IsZero() {
			return
		}
		l := s.loadMap[workerID]
		if l.Devices == nil {
			l.Devices = map[string]int64{}
		}
		l.Count = max(int64(0), l.Count+dCount)
		l.Running = max(int64(0), l.Running+dRunning)
		l.CPUm = max(int64(0), l.CPUm+dCPU)
		l.MemoryMB = max(int64(0), l.MemoryMB+dMem)
		for class, delta := range devs {
			if next := l.Devices[class] + delta; next > 0 {
				l.Devices[class] = next
			} else {
				delete(l.Devices, class)
			}
		}
		s.loadMap[workerID] = l
	}
	if tx != nil {
		tx.OnCommit(apply)
		return
	}
	apply(context.Background())
}

// loads is what the workspaces of each worker hold, for placement. Cached for
// placementCacheTTL on the read pool with O(1) local commit deltas.
func (s *Workspaces) loads(ctx context.Context, q db.DBTX) (map[uuid.UUID]workers.Load, error) {
	s.loadMu.Lock()
	if !s.loadAt.IsZero() && time.Since(s.loadAt) < placementCacheTTL {
		out := cloneLoadMap(s.loadMap)
		s.loadMu.Unlock()
		return out, nil
	}
	startGen := s.loadGen
	s.loadMu.Unlock()

	pool := s.readPool()
	// An active transaction on the primary pool must query its own connection
	// directly and not wait on singleflight or the pool, which would deadlock
	// when concurrent transactions saturate pool_max_conns waiting on row locks.
	if tx, ok := q.(*db.Tx); ok && tx.Active() && (pool == nil || s.d == nil || pool == s.d.Pool) {
		fetched, err := fetchWorkerLoads(ctx, tx)
		if err != nil {
			return nil, err
		}
		s.loadMu.Lock()
		if s.loadGen == startGen {
			s.loadMap = fetched
			s.loadAt = time.Now()
		}
		s.loadMu.Unlock()
		return cloneLoadMap(fetched), nil
	}

	src := q
	if pool != nil {
		src = pool
	}
	v, err, _ := s.loadGroup.Do("loads", func() (any, error) {
		s.loadMu.Lock()
		if !s.loadAt.IsZero() && time.Since(s.loadAt) < placementCacheTTL {
			out := cloneLoadMap(s.loadMap)
			s.loadMu.Unlock()
			return out, nil
		}
		startGen := s.loadGen
		s.loadMu.Unlock()

		fetched, err := fetchWorkerLoads(ctx, src)
		if err != nil {
			return nil, err
		}
		s.loadMu.Lock()
		if s.loadGen == startGen {
			s.loadMap = fetched
			s.loadAt = time.Now()
		} else {
			s.loadAt = time.Time{}
		}
		s.loadMu.Unlock()
		return cloneLoadMap(fetched), nil
	})
	if err != nil {
		return nil, err
	}
	return cloneLoadMap(v.(map[uuid.UUID]workers.Load)), nil
}

// loadOne is what the workspaces of a single worker hold.
func (s *Workspaces) loadOne(ctx context.Context, q db.DBTX, id uuid.UUID) (workers.Load, error) {
	all, err := s.loads(ctx, q)
	if err != nil {
		return workers.Load{}, err
	}
	return cloneLoad(all[id]), nil
}

func (s *Workspaces) forgetWorker(id uuid.UUID) {
	s.mu.Lock()
	delete(s.read, id)
	s.mu.Unlock()
	s.loadMu.Lock()
	delete(s.loadMap, id)
	s.loadMu.Unlock()
}
