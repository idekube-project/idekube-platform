package jobs

import (
	"context"
	"testing"
	"time"
)

func TestPruneSkipsUnchangedOffKindsWithinInterval(t *testing.T) {
	active := false
	r := New(nil, nil, nil, "replica-1")
	r.Active = func(string) bool { return active }
	r.Register(Kind{Name: "plugin.tick", Run: func(context.Context, *Job) error { return nil }})

	r.schedMu.Lock()
	r.syncedOff = []string{"plugin.tick"}
	r.offSynced = true
	r.lastPrune = time.Now()
	r.schedMu.Unlock()

	// Unchanged off set within pruneInterval must not touch the database.
	if err := r.prune(t.Context()); err != nil {
		t.Fatalf("prune returned unexpected error: %v", err)
	}

	// Turning the plugin back on clears syncedOff without touching the database.
	active = true
	if err := r.prune(t.Context()); err != nil {
		t.Fatalf("prune with no off kinds returned unexpected error: %v", err)
	}
	r.schedMu.Lock()
	synced := r.syncedOff
	r.schedMu.Unlock()
	if len(synced) != 0 {
		t.Fatalf("expected syncedOff to be cleared, got %v", synced)
	}
}

func TestEmptyActiveKindsAndRenewSkipDB(t *testing.T) {
	r := New(nil, nil, nil, "replica-1")
	r.Active = func(string) bool { return false }
	r.Register(Kind{Name: "plugin.tick", Every: time.Minute, Run: func(context.Context, *Job) error { return nil }})

	if claimed, err := r.Claim(t.Context(), 4); err != nil || len(claimed) != 0 {
		t.Fatalf("Claim with no active kinds = (%v, %v), want (nil, nil)", claimed, err)
	}
	if kept, err := r.Renew(t.Context(), nil); err != nil || len(kept) != 0 {
		t.Fatalf("Renew with empty slice = (%v, %v), want (nil, nil)", kept, err)
	}
	if Poll != 10*time.Second {
		t.Fatalf("Poll = %v, want 10s", Poll)
	}
}
