package db

import (
	"context"
	"time"
)

// Evidence that the database moved back in time. Strong kinds (POSITION_AHEAD, EPOCH_REGRESSION) change the database
// generation; UNRECORDED_AFTER_HWM is only recorded and alerted.
type Evidence struct {
	Kind               string
	Source             string
	Detail             string
	Observed           time.Time
	ObservedGeneration int64
}

// EvidenceReporter is the part of the recovery state that readers of positions need; process assembly passes the
// RecoveryState implementation.
type EvidenceReporter interface {
	ReportEvidence(ctx context.Context, ev Evidence) error
}

const evidencePositionAhead = "POSITION_AHEAD"
