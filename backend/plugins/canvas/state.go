package canvas

import "github.com/google/uuid"

// SyncState is the explicit snapshot/resync lifecycle of a canvas_activities row.
type SyncState string

const (
	SyncPending SyncState = "pending"
	SyncSyncing SyncState = "syncing"
	SyncReady   SyncState = "ready"
	SyncFailed  SyncState = "failed"
)

// LaunchKind distinguishes LTI deep-linking placements from resource-link opens.
type LaunchKind string

const (
	LaunchDeepLink     LaunchKind = "deep_link"
	LaunchResourceLink LaunchKind = "resource_link"
)

// LaunchConnection classifies how an LMS person relates to the caller.
type LaunchConnection string

const (
	ConnYou     LaunchConnection = "you"
	ConnAnother LaunchConnection = "another"
	ConnNone    LaunchConnection = "none"
)

func (l Launch) kind() LaunchKind {
	if l.Kind != "" {
		return l.Kind
	}
	// Rolling-upgrade fallback for pre-existing Valkey launch records without Kind.
	if l.ReturnURL != "" {
		return LaunchDeepLink
	}
	return LaunchResourceLink
}

// CanClaim reports whether caller is permitted to claim/connect this launch.
// Once a launch ID has been bound to a platform user (ClaimedBy), another
// account cannot hijack that launch even after disconnection.
func (l Launch) CanClaim(caller uuid.UUID) bool {
	return l.ClaimedBy == nil || *l.ClaimedBy == caller
}
