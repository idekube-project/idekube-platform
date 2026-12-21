package storage

import (
	"github.com/idekube-project/idekube-platform/backend/modules/storage/store"
)

// VolumeKind distinguishes platform-managed PVCs from admin-adopted external PVCs.
type VolumeKind uint8

const (
	KindManaged VolumeKind = iota
	KindExternal
)

// VolumeState is the explicit unified lifecycle state of a volume row,
// collapsing the overlapping (phase, archive, clone_pending, worker_id,
// deleted_at) columns into a single unambiguous state machine.
type VolumeState uint8

const (
	StateUnbound VolumeState = iota
	StatePending
	StateCloning
	StateReady
	StateArchivingUpload  // archive = 'out' (uploading PVC contents to object store)
	StateArchivingRelease // archive = 'archived' && phase != 'archived' (releasing PVC on worker)
	StateArchived         // archive = 'archived' && phase == 'archived' (no cluster PVC)
	StateRestoring        // archive = 'in' (recreating PVC and restoring from object store)
	StateRestoreFailed
	StateFailed
	StateLost
	StateDeleting
)

// Classify derives the explicit kind and lifecycle state of a volume row.
func Classify(v store.Volume) (VolumeKind, VolumeState) {
	kind := KindManaged
	if v.ExternalClaim != "" {
		kind = KindExternal
	}
	if v.DeletedAt != nil || v.Phase == "deleting" {
		return kind, StateDeleting
	}
	if v.Archive != nil {
		switch *v.Archive {
		case archiveOut:
			return kind, StateArchivingUpload
		case archiveArchived:
			if v.Phase == archived {
				return kind, StateArchived
			}
			return kind, StateArchivingRelease
		case archiveIn:
			if v.Phase == "failed" {
				return kind, StateRestoreFailed
			}
			return kind, StateRestoring
		}
	}
	if v.WorkerID == nil {
		return kind, StateUnbound
	}
	if v.ClonePending && v.CloneOf != nil {
		if v.Phase == "failed" {
			return kind, StateFailed
		}
		return kind, StateCloning
	}
	switch v.Phase {
	case "ready":
		return kind, StateReady
	case "lost":
		return kind, StateLost
	case "failed":
		return kind, StateFailed
	case "unbound":
		return kind, StateUnbound
	default:
		return kind, StatePending
	}
}

// CanBind reports whether a volume is eligible to be bound to a worker.
func CanBind(kind VolumeKind, state VolumeState) bool {
	return kind == KindManaged && state == StateUnbound
}

// CanMount reports whether a volume may be newly mounted onto a workspace.
func CanMount(state VolumeState) bool {
	switch state {
	case StateUnbound, StatePending, StateCloning, StateReady, StateFailed:
		return true
	default:
		return false
	}
}

// CanResize reports whether a volume's size_mb may be increased.
func CanResize(kind VolumeKind, state VolumeState) bool {
	if kind != KindManaged {
		return false
	}
	switch state {
	case StateUnbound, StatePending, StateCloning, StateReady:
		return true
	default:
		return false
	}
}

// CanArchive reports whether a volume may start an archive transfer.
func CanArchive(kind VolumeKind, state VolumeState) bool {
	return kind == KindManaged && state == StateReady
}

// CanCancelArchive preserves the last complete copy on either side of a transfer.
func CanCancelArchive(kind VolumeKind, state VolumeState) bool {
	return kind == KindManaged && (state == StateArchivingUpload || state == StateRestoreFailed)
}

// CanRestore reports whether a volume is fully archived (PVC already released)
// and eligible to be restored.
func CanRestore(kind VolumeKind, state VolumeState) bool {
	return kind == KindManaged && state == StateArchived
}

// CanRecreate reports whether a lost managed volume may be recreated empty.
func CanRecreate(kind VolumeKind, state VolumeState) bool {
	return kind == KindManaged && state == StateLost
}

// IsArchivedOrTransferring reports whether the volume is in any archive/restore phase.
func IsArchivedOrTransferring(state VolumeState) bool {
	switch state {
	case StateArchivingUpload, StateArchivingRelease, StateArchived, StateRestoring, StateRestoreFailed:
		return true
	default:
		return false
	}
}
