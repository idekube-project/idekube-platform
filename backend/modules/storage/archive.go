package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/valkey-io/valkey-go"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/objectstore"
	"github.com/idekube-project/idekube-platform/backend/core/reconcile"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/storage/store"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/sidecar"
)

// An archived volume's contents are in the object store, under the
// transfer that moved them out, and its claim is gone from its worker's
// cluster. Archiving and restoring are transfers the worker's agent runs: it
// asks for where each object of a transfer goes, and the control plane,
// which alone holds the store's keys, names it for a while.

const (
	// The state of a volume's archive, as the archive column holds it.
	archiveOut      = "out"
	archiveArchived = "archived"
	archiveIn       = "in"
	// The phases of a volume on its way, and kept, out of its worker.
	archiving = "archiving"
	archived  = "archived"
	restoring = "restoring"
	// How long a worker may read or write an object of a transfer.
	transferTTL = time.Hour
	// The job that removes what an archive left in the object store.
	dropArchive = "storage.drop_archive"
	idleArchive = "storage.archive_idle"
	gcArchive   = "storage.gc_archives"

	// Grace window before unreferenced object-store archive prefixes are swept,
	// so in-flight uploads that haven't finished committing are never touched.
	gcGraceWindow       = 2 * time.Hour
	gcMaxPrefixesPerRun = 5000
	gcLookupBatchSize   = 200
	gcCursorTTL         = 7 * 24 * time.Hour

	drainBatchSize   = 50
	drainMaxInFlight = 16
)

type ArchiveSettings struct {
	AfterDays int `json:"after_days" unit:"days" minimum:"0" doc:"Archive a volume nobody mounted for this long, once no running workspace mounts it; 0 archives none on its own."`
}

var ArchiveSection = settings.New("archive", "Archives", func() ArchiveSettings { return ArchiveSettings{} })

// prefix is where the objects of a volume's transfer are.
func prefix(volume string, transfer uuid.UUID) string {
	return fmt.Sprintf("archives/%s/%s/", volume, transfer)
}

var object = regexp.MustCompile(`^(manifest|part-\d{5})$`)

// target names where an object of a transfer goes, for the worker that runs
// it: written to while the volume moves out, read from while it moves in.
func (v *Volumes) target(ctx context.Context, on uuid.UUID, t *workerv1.TransferTarget) (proto.Message, error) {
	transfer, err := uuid.Parse(t.Transfer)
	if err != nil || !object.MatchString(t.Object) {
		return nil, apierr.Invalid("not an object of a transfer")
	}
	row, err := store.New(v.d.Pool).Transferring(ctx, t.Volume)
	if db.IsNotFound(err) || err == nil && (row.WorkerID == nil || *row.WorkerID != on ||
		row.TransferID == nil || *row.TransferID != transfer || row.Archive == nil || *row.Archive == archiveArchived) {
		return nil, apierr.NotFound("not_found", "no such transfer on this worker")
	}
	if err != nil {
		return nil, err
	}
	cfg, err := v.workers.Config(ctx, v.d.Pool, on)
	if err != nil {
		return nil, err
	}
	name := prefix(t.Volume, transfer) + t.Object
	var url string
	if *row.Archive == archiveOut {
		url, err = v.d.Objects.PresignPut(ctx, name, transferTTL, cfg.ObjectStorageEndpoint)
	} else {
		url, err = v.d.Objects.Presign(ctx, name, transferTTL, cfg.ObjectStorageEndpoint)
	}
	if err != nil {
		return nil, err
	}
	return &workerv1.BlobURL{Url: url}, nil
}

// transferOf is what a volume's spec asks of its transfer; nil when none.
func transferOf(volume store.Volume) *workerv1.Transfer {
	if volume.TransferID == nil || volume.Archive == nil {
		return nil
	}
	direction := map[string]workerv1.TransferDirection{
		archiveOut: workerv1.TransferDirection_TRANSFER_DIRECTION_OUT,
		archiveIn:  workerv1.TransferDirection_TRANSFER_DIRECTION_IN,
	}[*volume.Archive]
	if direction == workerv1.TransferDirection_TRANSFER_DIRECTION_UNSPECIFIED {
		return nil
	}
	return &workerv1.Transfer{Id: volume.TransferID.String(), Direction: direction}
}

var errIncompleteArchive = errors.New("archive verification failed: invalid manifest or incomplete parts")

func (v *Volumes) archiveBytes(ctx context.Context, key string) (int64, error) {
	const maxManifest = 64 << 10
	var manifestBytes, total int64
	seen := map[int]bool{}
	err := v.d.Objects.WalkPrefix(ctx, key, func(obj objectstore.Object) error {
		name := strings.TrimPrefix(obj.Name, key)
		if !object.MatchString(name) || obj.Size <= 0 {
			return errIncompleteArchive
		}
		if name == "manifest" {
			if manifestBytes != 0 || obj.Size > maxManifest {
				return errIncompleteArchive
			}
			manifestBytes = obj.Size
			return nil
		}
		n, err := strconv.Atoi(strings.TrimPrefix(name, "part-"))
		if err != nil || seen[n] || obj.Size > sidecar.PartSize {
			return errIncompleteArchive
		}
		seen[n] = true
		total += obj.Size
		return nil
	})
	if err != nil {
		return 0, err
	}
	if manifestBytes == 0 || total == 0 {
		return 0, errIncompleteArchive
	}
	r, err := v.d.Objects.Open(ctx, key+"manifest")
	if err != nil {
		return 0, err
	}
	defer func() { _ = r.Close() }()
	raw, err := io.ReadAll(io.LimitReader(r, manifestBytes+1))
	if err != nil {
		return 0, err
	}
	var manifest sidecar.Manifest
	if int64(len(raw)) != manifestBytes || json.Unmarshal(raw, &manifest) != nil ||
		manifest.Parts != len(seen) || manifest.Bytes != total {
		return 0, errIncompleteArchive
	}
	for i := range manifest.Parts {
		if !seen[i] {
			return 0, errIncompleteArchive
		}
	}
	return total, nil
}

// transferred records what a volume's transfer did once its worker says it
// is done: archived, its claim is to go; restored, it is a plain volume.
func (v *Volumes) transferred(ctx context.Context, volume store.Volume) (reconcile.Outcome, error) {
	switch *volume.Archive {
	case archiveOut:
		held, err := v.archiveBytes(ctx, prefix(volume.ID, *volume.TransferID))
		if errors.Is(err, errIncompleteArchive) {
			return reconcile.Outcome{Phase: "failed", Message: errIncompleteArchive.Error()}, nil
		}
		if err != nil {
			return reconcile.Outcome{}, err
		}
		sizeMB := (held + (1 << 20) - 1) >> 20
		err = db.In(ctx, v.d.Pool, func(tx *db.Tx) error {
			if sizeMB > volume.SizeMB {
				locked, err := v.teams.Lock(ctx, tx, volume.TeamID)
				if err != nil {
					return err
				}
				if err := v.teams.Admit(ctx, tx, locked, volume.CreatedBy, false, team.Delta{
					Dimension: "archive_mb", Held: volume.SizeMB, N: sizeMB - volume.SizeMB,
				}); err != nil {
					return err
				}
			}
			n, err := store.New(tx).Archived(ctx, store.ArchivedParams{
				ID: volume.ID, TransferID: volume.TransferID, ArchivedMb: &sizeMB, Generation: volume.Generation, Claims: volume.Claims,
			})
			if err != nil || n == 0 {
				return err
			}
			v.requested(tx)
			return nil
		})
		return reconcile.Outcome{Phase: archiving, Message: "releasing active storage", Requeue: reconcile.Retry}, err
	default:
		err := db.In(ctx, v.d.Pool, func(tx *db.Tx) error {
			n, err := store.New(tx).Restored(ctx, store.RestoredParams{ID: volume.ID, TransferID: volume.TransferID, Generation: volume.Generation, Claims: volume.Claims})
			if err != nil || n == 0 {
				return err
			}
			return v.drop(ctx, tx, volume.ID, *volume.TransferID)
		})
		return reconcile.Outcome{Phase: "ready"}, err
	}
}

// drop has what a transfer left in the object store removed.
func (v *Volumes) drop(ctx context.Context, tx *db.Tx, volume string, transfer uuid.UUID) error {
	key := prefix(volume, transfer)
	_, err := v.d.Jobs.Enqueue(ctx, tx, dropArchive, map[string]string{"prefix": key}, jobs.Options{Key: dropArchive + ":" + key})
	return err
}

func (v *Volumes) dropped(ctx context.Context, job *jobs.Job) error {
	payload, err := jobs.Decode[struct {
		Prefix string `json:"prefix"`
	}](job)
	if err != nil || payload.Prefix == "" {
		return apierr.Permanent(fmt.Errorf("no archive named: %w", err))
	}
	return v.d.Objects.DeleteAll(ctx, payload.Prefix)
}

func parseArchivePrefix(name string) (pfx string, transferID uuid.UUID, ok bool) {
	rest, found := strings.CutPrefix(name, "archives/")
	if !found {
		return "", uuid.Nil, false
	}
	volID, afterVol, found := strings.Cut(rest, "/")
	if !found || volID == "" {
		return "", uuid.Nil, false
	}
	rawUUID, afterUUID, found := strings.Cut(afterVol, "/")
	if !found || rawUUID == "" || afterUUID == "" {
		return "", uuid.Nil, false
	}
	id, err := uuid.Parse(rawUUID)
	if err != nil {
		return "", uuid.Nil, false
	}
	return "archives/" + volID + "/" + rawUUID + "/", id, true
}

// gcArchives scans object storage under archives/ and deletes archive prefixes
// older than gcGraceWindow whose transfer_id is no longer referenced by any
// volume row on the primary database. A persisted cursor advances across runs
// so orphans beyond gcMaxPrefixesPerRun active prefixes are never starved.
func (v *Volumes) gcArchives(ctx context.Context, job *jobs.Job) error {
	err := v.gcArchivesWith(ctx, job, time.Now(), func(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]struct{}, error) {
		rows, err := store.New(v.d.Pool).ActiveArchiveTransfers(ctx, ids)
		if err != nil {
			return nil, err
		}
		active := make(map[uuid.UUID]struct{}, len(rows))
		for _, id := range rows {
			if id != nil {
				active[*id] = struct{}{}
			}
		}
		return active, nil
	})
	if err == nil {
		v.recordGCSuccess("storage.gc_archives")
	}
	return err
}

func (v *Volumes) loadGCCursor(ctx context.Context) string {
	if v.d != nil && v.d.Bus != nil && v.d.Bus.Client != nil {
		key := v.d.Bus.Key("storage", "gc_archives", "cursor")
		val, err := v.d.Bus.Client.Do(ctx, v.d.Bus.Client.B().Get().Key(key).Build()).ToString()
		if err == nil {
			return val
		}
		if valkey.IsValkeyNil(err) {
			return ""
		}
		logging.For("storage").WarnContext(ctx, "read archive gc cursor failed; falling back to local cursor", "error", err)
	}
	v.gcMu.Lock()
	defer v.gcMu.Unlock()
	return v.gcCursor
}

func (v *Volumes) saveGCCursor(ctx context.Context, cursor string) {
	v.gcMu.Lock()
	v.gcCursor = cursor
	v.gcMu.Unlock()
	if v.d != nil && v.d.Bus != nil && v.d.Bus.Client != nil {
		key := v.d.Bus.Key("storage", "gc_archives", "cursor")
		var err error
		if cursor == "" {
			err = v.d.Bus.Client.Do(ctx, v.d.Bus.Client.B().Del().Key(key).Build()).Error()
		} else {
			err = v.d.Bus.Client.Do(ctx, v.d.Bus.Client.B().Set().Key(key).Value(cursor).Ex(gcCursorTTL).Build()).Error()
		}
		if err != nil {
			logging.For("storage").WarnContext(ctx, "save archive gc cursor failed", "error", err)
		}
	}
}

type archiveCandidate struct {
	prefix     string
	transferID uuid.UUID
	latest     time.Time
}

func (v *Volumes) scanArchivePrefixes(ctx context.Context, cursor string, maxPrefixes int) (map[string]*archiveCandidate, string, bool, error) {
	seen := map[string]*archiveCandidate{}
	lastPrefix := ""
	truncated := false
	errStop := errors.New("gc prefix cap reached")
	err := v.d.Objects.WalkPrefix(ctx, "archives/", func(obj objectstore.Object) error {
		pfx, id, ok := parseArchivePrefix(obj.Name)
		if !ok {
			return nil
		}
		if cursor != "" && pfx <= cursor {
			return nil
		}
		cand, exists := seen[pfx]
		if !exists {
			if len(seen) >= maxPrefixes {
				truncated = true
				return errStop
			}
			cand = &archiveCandidate{prefix: pfx, transferID: id, latest: obj.LastModified}
			seen[pfx] = cand
			if pfx > lastPrefix {
				lastPrefix = pfx
			}
			return nil
		}
		if obj.LastModified.After(cand.latest) {
			cand.latest = obj.LastModified
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStop) {
		return nil, "", false, err
	}
	return seen, lastPrefix, truncated, nil
}

func (v *Volumes) gcArchivesWith(ctx context.Context, job *jobs.Job, now time.Time, lookup func(context.Context, []uuid.UUID) (map[uuid.UUID]struct{}, error)) error {
	return v.gcArchivesPage(ctx, job, now, gcMaxPrefixesPerRun, lookup)
}

func (v *Volumes) gcArchivesPage(ctx context.Context, job *jobs.Job, now time.Time, maxPrefixes int, lookup func(context.Context, []uuid.UUID) (map[uuid.UUID]struct{}, error)) error {
	if !v.d.Objects.Configured() || !v.d.Objects.Available() {
		return nil
	}
	cursor := v.loadGCCursor(ctx)
	seen, lastPrefix, truncated, err := v.scanArchivePrefixes(ctx, cursor, maxPrefixes)
	if err != nil {
		return err
	}
	// If everything past the saved cursor was already removed, wrap immediately.
	if cursor != "" && len(seen) == 0 && !truncated {
		seen, lastPrefix, truncated, err = v.scanArchivePrefixes(ctx, "", maxPrefixes)
		if err != nil {
			return err
		}
	}
	var candidates []*archiveCandidate
	for _, cand := range seen {
		if !cand.latest.IsZero() && now.Sub(cand.latest) >= gcGraceWindow {
			candidates = append(candidates, cand)
		}
	}
	deleted := 0
	for chunk := range slices.Chunk(candidates, gcLookupBatchSize) {
		ids := make([]uuid.UUID, len(chunk))
		for i, c := range chunk {
			ids[i] = c.transferID
		}
		active, err := lookup(ctx, ids)
		if err != nil {
			return err
		}
		for _, c := range chunk {
			if _, ok := active[c.transferID]; ok {
				continue
			}
			if err := v.d.Objects.DeletePrefix(ctx, c.prefix); err != nil {
				return err
			}
			deleted++
		}
	}
	nextCursor := ""
	if truncated {
		nextCursor = lastPrefix
	}
	v.saveGCCursor(ctx, nextCursor)
	if job != nil {
		job.Result = map[string]int{"scanned": len(seen), "candidates": len(candidates), "deleted": deleted}
	}
	return nil
}

// archive asks for a volume to be archived: no workspace that runs may
// mount it meanwhile.
func (v *Volumes) archive(ctx context.Context, tx *db.Tx, volume store.Volume) (store.Volume, error) {
	kind, state := Classify(volume)
	if kind == KindExternal {
		return volume, apierr.Conflict("volume_external", "an adopted external volume cannot be archived")
	}
	if !v.d.Objects.Configured() {
		return volume, objectstore.Unset()
	}
	if !v.d.Objects.Available() {
		return volume, objectstore.ErrUnavailable()
	}
	if !CanArchive(kind, state) {
		return volume, apierr.Conflict("volume_not_ready", "only a ready volume is archived")
	}
	q := store.New(tx)
	used, err := q.InUse(ctx, volume.ID)
	if err != nil {
		return volume, err
	}
	if used {
		return volume, apierr.Conflict("volume_in_use", "stop the workspaces that mount the volume first")
	}
	if err := checkCopying(ctx, q, []string{volume.ID}); err != nil {
		return volume, err
	}
	locked, err := v.teams.Lock(ctx, tx, volume.TeamID)
	if err != nil {
		return volume, err
	}
	if err := v.teams.Admit(ctx, tx, locked, volume.CreatedBy, false, team.Delta{Dimension: "archive_mb", N: volume.SizeMB}); err != nil {
		return volume, err
	}
	archiving, err := q.Archive(ctx, store.ArchiveParams{ID: volume.ID, TransferID: new(uuid.New())})
	if db.IsNotFound(err) {
		return volume, apierr.Conflict("volume_not_ready", "only a ready volume is archived")
	}
	if err != nil {
		return volume, err
	}
	v.requested(tx)
	return archiving, nil
}

// archiveAs archives a volume actor may change, which the caller locked.
func (v *Volumes) archiveAs(ctx context.Context, tx *db.Tx, actor *authz.Principal, volume store.Volume) (store.Volume, error) {
	volume, err := v.archive(ctx, tx, volume)
	if err != nil {
		return volume, err
	}
	return volume, v.d.Audit.Record(audit.WithTeam(ctx, volume.TeamID), tx, actor, "volume.archive", volume.ID, audit.Detail{"name": volume.Name})
}

// VolumeRestore names the worker cluster to restore an archived volume to.
type VolumeRestore struct {
	WorkerID api.Nullable[uuid.UUID] `json:"worker_id,omitzero" doc:"The worker to restore it to; unset restores to its current worker."`
}

// restore brings an archived volume actor may change back, on the chosen
// worker (or its current one), if its team has room for it; the caller locked it.
func (v *Volumes) restore(ctx context.Context, tx *db.Tx, actor *authz.Principal, volume store.Volume, workerID api.Nullable[uuid.UUID]) (store.Volume, error) {
	if !v.d.Objects.Configured() {
		return volume, objectstore.Unset()
	}
	if !v.d.Objects.Available() {
		return volume, objectstore.ErrUnavailable()
	}
	kind, state := Classify(volume)
	if !CanRestore(kind, state) {
		return volume, apierr.Conflict("volume_not_archived", "only an archived volume is restored")
	}
	var (
		target   uuid.UUID
		changing bool
	)
	switch {
	case workerID.Valid && workerID.Value != uuid.Nil:
		target = workerID.Value
		changing = volume.WorkerID == nil || *volume.WorkerID != target
	case volume.WorkerID != nil:
		target = *volume.WorkerID
	default:
		return volume, apierr.Invalid("select a location to restore this archived volume")
	}
	needs := workers.Need{
		VolumeClass: volume.Class,
		Volume:      true,
		StorageMB:   volume.SizeMB,
		Features:    []worker.Feature{worker.VolumeTransfers},
	}
	var (
		cfg worker.Config
		err error
	)
	if changing {
		cfg, err = v.workers.Pick(ctx, tx, target, needs)
	} else {
		cfg, err = v.workers.Offers(ctx, tx, target, needs)
	}
	if err != nil {
		return volume, err
	}
	class, ok := cfg.VolumeClass(volume.Class)
	if !ok {
		return volume, apierr.New(http.StatusUnprocessableEntity, "worker_unoffered",
			"volume class %q is not available in this environment", volume.Class)
	}
	if class.Shared != volume.Shared {
		return volume, apierr.New(http.StatusUnprocessableEntity, "volume_class_incompatible",
			"volume class %q on the target location has a different sharing mode than the volume", volume.Class)
	}
	locked, err := v.teams.Lock(ctx, tx, volume.TeamID)
	if err != nil {
		return volume, err
	}
	if err := v.teams.Admit(ctx, tx, locked, volume.CreatedBy, false, team.Delta{Dimension: "storage_mb", N: volume.SizeMB}); err != nil {
		return volume, err
	}
	q := store.New(tx)
	clearAutoDelete := false
	if changing {
		// Workspaces are pinned to their worker; moving an archived volume to
		// another worker detaches any stopped workspaces that still referenced it.
		detached, err := q.DetachAllMounts(ctx, volume.ID)
		if err != nil {
			return volume, err
		}
		if err := q.ClearReleases(ctx, volume.ID); err != nil {
			return volume, err
		}
		clearAutoDelete = detached > 0 || volume.AutoDelete
	}
	restoring, err := q.Restore(ctx, store.RestoreParams{
		ID: volume.ID, WorkerID: target, ClearAutoDelete: clearAutoDelete,
	})
	if db.IsNotFound(err) {
		return volume, apierr.Conflict("volume_not_archived", "only an archived volume is restored")
	}
	if err != nil {
		return volume, err
	}
	v.requested(tx)
	detail := audit.Detail{"name": volume.Name, "worker": target.String()}
	if changing && volume.WorkerID != nil {
		detail["from_worker"] = volume.WorkerID.String()
	}
	return restoring, v.d.Audit.Record(audit.WithTeam(ctx, volume.TeamID), tx, actor, "volume.restore", volume.ID, detail)
}

// archiveIdle archives the volumes nobody used for as long as the settings
// say, a few at a time.
func (v *Volumes) archiveIdle(ctx context.Context, job *jobs.Job) error {
	days := ArchiveSection.Of(v.d.Settings).AfterDays
	if days == 0 || !v.d.Objects.Configured() || !v.d.Objects.Available() {
		return nil
	}
	ids, err := store.New(v.d.Pool).IdleVolumes(ctx, store.IdleVolumesParams{Days: int32(days), Lim: 50})
	if err != nil {
		return err
	}
	archived := 0
	for _, id := range ids {
		err := db.In(ctx, v.d.Pool, func(tx *db.Tx) error {
			volume, err := store.New(tx).GetVolume(ctx, id)
			if err != nil {
				return err
			}
			if _, err := v.teams.Lock(ctx, tx, volume.TeamID); err != nil {
				return err
			}
			if volume, err = store.New(tx).LockVolume(ctx, id); err != nil {
				return err
			}
			if _, err := v.archive(ctx, tx, volume); err != nil {
				return err
			}
			archived++
			return v.d.Audit.Record(audit.WithTeam(ctx, volume.TeamID), tx, nil, "volume.archive", id, audit.Detail{"name": volume.Name, "idle_days": days})
		})
		// One that cannot be archived now, e.g. its worker is outdated, is
		// tried again at the next run.
		if conflict, ok := errors.AsType[*apierr.Error](err); err != nil && (!ok || (conflict.Status != http.StatusConflict && conflict.Code != "quota_exceeded.archive_mb")) {
			return err
		}
	}
	if job != nil {
		job.Result = map[string]int{"archived": archived}
	}
	v.recordGCSuccess("storage.archive_idle")
	return nil
}

// Archived names the volumes a workspace mounts that are archived, or on
// their way: it does not start until each is restored or no longer mounted.
func Archived(ctx context.Context, q db.DBTX, workspace string) ([]string, error) {
	return store.New(q).ArchivedMounts(ctx, workspace)
}

func (v *Volumes) archiveRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "volumes") }
	maintainScope := api.Scoped("volumes:write", Maintain, Manage)

	out := op(http.MethodPost, "/v1/volumes/{volume_id}/archive", "archive_volume")
	out.Description = "Move a ready volume's contents to the object store and free its storage. No workspace that runs may mount it."
	api.Register(a, out, maintainScope,
		func(ctx context.Context, r *api.Request, in *VolumePath) (*api.Body[VolumeOut], error) {
			volume, err := v.maintain(ctx, r.Tx, r.Actor, in.VolumeID)
			if err != nil {
				return nil, err
			}
			volume, err = v.archiveAs(ctx, r.Tx, r.Actor, volume)
			return v.reply(ctx, r.Tx, r.Actor, volume, err)
		})

	restore := op(http.MethodPost, "/v1/volumes/{volume_id}/restore", "restore_volume")
	restore.Description = "Bring an archived volume back to its worker or a chosen worker cluster, holding what it held; it is ready once its contents are."
	api.Register(a, restore, maintainScope,
		func(ctx context.Context, r *api.Request, in *struct {
			VolumePath
			Body *VolumeRestore
		},
		) (*api.Body[VolumeOut], error) {
			volume, err := v.maintain(ctx, r.Tx, r.Actor, in.VolumeID)
			if err != nil {
				return nil, err
			}
			var workerID api.Nullable[uuid.UUID]
			if in.Body != nil {
				workerID = in.Body.WorkerID
			}
			volume, err = v.restore(ctx, r.Tx, r.Actor, volume, workerID)
			return v.reply(ctx, r.Tx, r.Actor, volume, err)
		})

	cancel := op(http.MethodPost, "/v1/volumes/{volume_id}/archive/cancel", "cancel_volume_archive")
	cancel.Description = "Cancel an archive upload and keep the original volume, or roll back a failed restore and keep its archive."
	api.Register(a, cancel, maintainScope,
		func(ctx context.Context, r *api.Request, in *VolumePath) (*api.Body[VolumeOut], error) {
			volume, err := v.maintain(ctx, r.Tx, r.Actor, in.VolumeID)
			if err != nil {
				return nil, err
			}
			kind, state := Classify(volume)
			if !CanCancelArchive(kind, state) {
				return nil, apierr.Conflict("volume_not_archiving", "there is no upload or failed restore to cancel")
			}
			kept, err := store.New(r.Tx).CancelArchive(ctx, volume.ID)
			if db.IsNotFound(err) {
				return nil, apierr.Conflict("volume_not_archiving", "the volume is not being archived")
			}
			if err != nil {
				return nil, err
			}
			if state == StateArchivingUpload {
				if err := v.drop(ctx, r.Tx, volume.ID, *volume.TransferID); err != nil {
					return nil, err
				}
			}
			v.requested(r.Tx)
			if err := v.d.Audit.Record(audit.WithTeam(ctx, volume.TeamID), r.Tx, r.Actor, "volume.archive_cancel", volume.ID, audit.Detail{"name": volume.Name, "direction": *volume.Archive}); err != nil {
				return nil, err
			}
			return v.reply(ctx, r.Tx, r.Actor, kept, nil)
		})
}

// archivedEvent tells a volume's people it was archived.
func (v *Volumes) archivedEvent(ctx context.Context, tx *db.Tx, volume store.Volume) error {
	detail := map[string]any{"name": volume.Name, "team": volume.TeamID}
	if volume.CreatedBy != nil {
		detail["creator"] = *volume.CreatedBy
	}
	return v.d.Events.Publish(ctx, tx, events.Event{
		ID: fmt.Sprintf("volume.archived:%s:%s", volume.ID, volume.TransferID), Type: "volume.archived", Target: volume.ID, Detail: detail,
	})
}

// drain archives ready volumes on a worker in bounded chunks capped by
// drainMaxInFlight concurrent transfers, and reports how many volumes are
// still ready or archiving.
func (v *Volumes) drain(ctx context.Context, tx *db.Tx, workerID uuid.UUID) (workers.DrainResult, error) {
	q := store.New(tx)
	inFlight, err := q.InFlightArchivesOnWorker(ctx, &workerID)
	if err != nil {
		return workers.DrainResult{}, err
	}
	var ids []string
	if inFlight < drainMaxInFlight {
		lim := min(int32(drainBatchSize), int32(drainMaxInFlight-inFlight))
		ids, err = q.DrainableOnWorker(ctx, store.DrainableOnWorkerParams{WorkerID: &workerID, Lim: lim})
		if err != nil {
			return workers.DrainResult{}, err
		}
	}
	if len(ids) > 0 {
		if !v.d.Objects.Configured() {
			return workers.DrainResult{
				Remaining: int64(len(ids)),
				Blocked:   "object storage is not configured; cannot archive volumes during drain",
			}, nil
		}
		if !v.d.Objects.Available() {
			return workers.DrainResult{
				Remaining: int64(len(ids)),
				Blocked:   "object storage is currently unavailable",
			}, nil
		}
		for _, id := range ids {
			volume, err := q.GetVolume(ctx, id)
			if db.IsNotFound(err) {
				continue
			}
			if err != nil {
				return workers.DrainResult{}, err
			}
			if _, err := v.teams.Lock(ctx, tx, volume.TeamID); err != nil {
				if apierr.IsNotFound(err) {
					continue
				}
				return workers.DrainResult{}, err
			}
			volume, err = q.LockVolume(ctx, id)
			if db.IsNotFound(err) {
				continue
			}
			if err != nil {
				return workers.DrainResult{}, err
			}
			if _, err := v.archive(ctx, tx, volume); err != nil {
				// A volume still settling its release, deleted concurrently, or no longer
				// ready is retried on the next tick; permanent failures block the drain
				// cleanly instead of failing the job while the worker stays draining.
				if apierr.IsNotFound(err) {
					continue
				}
				if conflict, ok := errors.AsType[*apierr.Error](err); ok && conflict.Status == http.StatusConflict {
					continue
				}
				classified := v.d.Errors.Classify(err)
				if classified.Permanent {
					logging.For("storage").WarnContext(ctx, "volume archive blocked during worker drain", "worker", workerID, "volume", id, "error", err)
					return workers.DrainResult{
						Remaining: int64(len(ids)),
						Blocked:   classified.Message,
					}, nil
				}
				return workers.DrainResult{}, err
			}
			if err := v.d.Audit.Record(audit.WithTeam(ctx, volume.TeamID), tx, nil, "volume.archive", id, audit.Detail{"name": volume.Name, "reason": "worker_drain"}); err != nil {
				return workers.DrainResult{}, err
			}
		}
	}
	remaining, err := q.ArchivingOnWorker(ctx, &workerID)
	if err != nil {
		return workers.DrainResult{}, err
	}
	failed, err := q.FailedArchiveOnWorker(ctx, &workerID)
	if err != nil {
		return workers.DrainResult{}, err
	}
	if remaining > 0 && failed > 0 && failed == remaining {
		return workers.DrainResult{
			Remaining: remaining,
			Blocked:   fmt.Sprintf("%d volume archive(s) failed; inspect volume status", failed),
		}, nil
	}
	return workers.DrainResult{Remaining: remaining}, nil
}
