package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

const trafficUpsertChunk = 500

// TrafficSample is a per-workspace network byte delta ingested via the legacy
// Usage fallback path while agents are rolling out meter.v1.
type TrafficSample struct {
	WorkspaceID string
	RxBytes     int64
	TxBytes     int64
}

func clampInt64(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

func usageSessionKey(w store.Workspace) string {
	var started int64
	if w.StartedAt != nil {
		started = w.StartedAt.UnixMicro()
	}
	return fmt.Sprintf("run:%s:%d:%d:%d", w.ID, w.Generation, w.Claims, started)
}

func openUsageSession(ctx context.Context, tx *db.Tx, w store.Workspace, now time.Time) error {
	devices := DecodeAccelerators(w.Accelerators, w.Accelerator, w.GPU)
	var gpuCount int32
	for _, d := range devices {
		gpuCount += int32(d.Count)
	}
	return store.New(tx).OpenUsageSession(ctx, store.OpenUsageSessionParams{
		WorkspaceID:    w.ID,
		TeamID:         w.TeamID,
		StartedAt:      now,
		CPUm:           w.CPUm,
		MemoryMB:       w.MemoryMB,
		GpuCount:       gpuCount,
		Accelerators:   encodeAccelerators(devices),
		EndUserSubject: w.EndUserSubject,
		IdempotencyKey: usageSessionKey(w),
	})
}

func closeUsageSession(ctx context.Context, tx *db.Tx, workspaceID string, now time.Time, reason CloseReason) error {
	return store.New(tx).CloseUsageSession(ctx, store.CloseUsageSessionParams{
		StoppedAt:   now,
		Reason:      string(reason),
		WorkspaceID: workspaceID,
	})
}

func closeUsageSessions(ctx context.Context, tx *db.Tx, workspaceIDs []string, now time.Time, reason CloseReason) error {
	if len(workspaceIDs) == 0 {
		return nil
	}
	return store.New(tx).CloseUsageSessions(ctx, store.CloseUsageSessionsParams{
		StoppedAt:    now,
		Reason:       string(reason),
		WorkspaceIds: workspaceIDs,
	})
}

// settle atomically checkpoints uncheckpointed workspace usage sessions and
// monotonic traffic meters for teamID inside team.Meter's transaction,
// returning exact unit-hours per billing dimension.
func (s *Workspaces) settle(ctx context.Context, tx *db.Tx, teamID uuid.UUID, now time.Time) (map[string]float64, error) {
	q := store.New(tx)
	sessions, err := q.SettleUsageSessions(ctx, store.SettleUsageSessionsParams{
		TeamID: teamID,
		Now:    now,
	})
	if err != nil {
		return nil, err
	}
	deltaBytes, err := q.SettleTrafficMeters(ctx, teamID)
	if err != nil {
		return nil, err
	}
	// Always expose compute and traffic keys so team.Meter knows session and
	// traffic settlement is authoritative and skips sampled Billable fallbacks.
	settled := map[string]float64{
		"cpu_m":      0,
		"memory_mb":  0,
		team.Traffic: 0,
	}
	for _, row := range sessions {
		hours := row.SettledSeconds / 3600.0
		if hours <= 0 {
			continue
		}
		settled["cpu_m"] += float64(row.CPUm) * hours
		settled["memory_mb"] += float64(row.MemoryMB) * hours
		devices := DecodeAccelerators(row.Accelerators, "", 0)
		for _, d := range devices {
			settled[team.Devices(d.Class)] += float64(d.Count) * hours
		}
		if len(devices) == 0 && row.GpuCount > 0 {
			settled[team.Devices("")] += float64(row.GpuCount) * hours
		}
	}
	if deltaBytes > 0 {
		// team.Prices.of(Traffic) multiplies by 3600/(1<<30), so deltaBytes/3600
		// unit-hours prices every transferred byte accurately.
		settled[team.Traffic] = deltaBytes / 3600.0
	}
	return settled, nil
}

type meterRow struct {
	ID              string `json:"id"`
	PodUID          string `json:"pod_uid"`
	RxBytesTotal    int64  `json:"rx_bytes_total"`
	TxBytesTotal    int64  `json:"tx_bytes_total"`
	CPUUsageMsTotal int64  `json:"cpu_usage_ms_total"`
}

func (s *Workspaces) meterReport(ctx context.Context, workerID uuid.UUID, req *workerv1.MeterReport) (proto.Message, error) {
	if req == nil || len(req.Workspaces) == 0 {
		return nil, nil
	}
	type key struct {
		id, podUID string
	}
	dedup := make(map[key]meterRow, len(req.Workspaces))
	for _, item := range req.Workspaces {
		if item == nil || item.Id == "" {
			continue
		}
		podUID := strings.TrimSpace(item.PodUid)
		if podUID == "" {
			podUID = "default"
		}
		k := key{id: item.Id, podUID: podUID}
		row := dedup[k]
		row.ID = item.Id
		row.PodUID = podUID
		row.RxBytesTotal = max(row.RxBytesTotal, clampInt64(item.NetworkRxBytesTotal))
		row.TxBytesTotal = max(row.TxBytesTotal, clampInt64(item.NetworkTxBytesTotal))
		row.CPUUsageMsTotal = max(row.CPUUsageMsTotal, clampInt64(item.CpuUsageMsTotal))
		dedup[k] = row
	}
	if len(dedup) == 0 {
		return nil, nil
	}
	rows := make([]meterRow, 0, len(dedup))
	for _, row := range dedup {
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b meterRow) int {
		if a.ID != b.ID {
			return strings.Compare(a.ID, b.ID)
		}
		return strings.Compare(a.PodUID, b.PodUID)
	})

	q := store.New(s.d.Pool)
	seq := clampInt64(req.Sequence)
	for chunk := range slices.Chunk(rows, trafficUpsertChunk) {
		raw, err := json.Marshal(chunk)
		if err != nil {
			return nil, err
		}
		if err := q.UpsertTrafficMeters(ctx, store.UpsertTrafficMetersParams{
			Boot:     req.Boot,
			Sequence: seq,
			Rows:     raw,
			WorkerID: workerID,
		}); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

type legacyTrafficRow struct {
	ID      string `json:"id"`
	RxBytes int64  `json:"rx_bytes"`
	TxBytes int64  `json:"tx_bytes"`
}

// RecordTraffic accumulates legacy delta traffic samples into
// workspace_traffic_meters, keyed by sample timestamp at so replays are ignored.
func (s *Workspaces) RecordTraffic(ctx context.Context, workerID uuid.UUID, at int64, samples []TrafficSample) error {
	if len(samples) == 0 {
		return nil
	}
	byID := make(map[string]legacyTrafficRow, len(samples))
	for _, sample := range samples {
		if sample.WorkspaceID == "" || (sample.RxBytes <= 0 && sample.TxBytes <= 0) {
			continue
		}
		row := byID[sample.WorkspaceID]
		row.ID = sample.WorkspaceID
		if sample.RxBytes > 0 {
			row.RxBytes += min(sample.RxBytes, math.MaxInt64-row.RxBytes)
		}
		if sample.TxBytes > 0 {
			row.TxBytes += min(sample.TxBytes, math.MaxInt64-row.TxBytes)
		}
		byID[sample.WorkspaceID] = row
	}
	if len(byID) == 0 {
		return nil
	}
	rows := make([]legacyTrafficRow, 0, len(byID))
	for _, row := range byID {
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b legacyTrafficRow) int {
		return strings.Compare(a.ID, b.ID)
	})

	q := store.New(s.d.Pool)
	for chunk := range slices.Chunk(rows, trafficUpsertChunk) {
		raw, err := json.Marshal(chunk)
		if err != nil {
			return err
		}
		if err := q.AccumulateLegacyTraffic(ctx, store.AccumulateLegacyTrafficParams{
			At:       at,
			Rows:     raw,
			WorkerID: workerID,
		}); err != nil {
			return err
		}
	}
	return nil
}

// RecordUsageTraffic bridges legacy observability Usage frames into
// workspace_traffic_meters during rolling upgrades, skipping workers whose
// agents already advertise meter.v1.
func (s *Workspaces) RecordUsageTraffic(ctx context.Context, workerID uuid.UUID, u *workerv1.Usage) error {
	if u == nil || len(u.Workspaces) == 0 {
		return nil
	}
	if s.workers != nil && s.workers.Registry != nil && s.workers.Registry.HasFeature(workerID, worker.Workspace, worker.Meter) {
		return nil
	}
	samples := make([]TrafficSample, 0, len(u.Workspaces))
	for _, w := range u.Workspaces {
		if w == nil || w.Id == "" || (w.NetworkRxBytes == 0 && w.NetworkTxBytes == 0) {
			continue
		}
		samples = append(samples, TrafficSample{
			WorkspaceID: w.Id,
			RxBytes:     clampInt64(w.NetworkRxBytes),
			TxBytes:     clampInt64(w.NetworkTxBytes),
		})
	}
	return s.RecordTraffic(ctx, workerID, u.At, samples)
}

// OrphanUsageSessions returns per-worker counts of open billing usage sessions
// whose workspaces are missing, soft-deleted, or no longer running.
func (s *Workspaces) OrphanUsageSessions(ctx context.Context) (map[string]int64, error) {
	pool := s.readPool()
	if pool == nil {
		return nil, nil
	}
	rows, err := store.New(pool).OrphanUsageSessionCounts(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[r.Worker] = r.N
	}
	return out, nil
}
