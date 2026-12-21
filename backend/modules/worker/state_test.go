package worker

import (
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

func TestOperationalStateGuards(t *testing.T) {
	if op := ClassifyWorker("maintenance", ""); op != OpMaintenanceManual {
		t.Fatalf("got %v, want OpMaintenanceManual", op)
	}
	if op := ClassifyWorker("maintenance", "db behind"); op != OpMaintenanceFenced {
		t.Fatalf("got %v, want OpMaintenanceFenced", op)
	}

	if err := ClassifyWorker("maintenance", "").CheckOffer(); err == nil {
		t.Fatal("maintenance worker must reject Offers")
	}
	if err := ClassifyWorker("draining", "").CheckOffer(); err == nil {
		t.Fatal("draining worker must reject Offers")
	}
	if err := ClassifyWorker("cordoned", "").CheckOffer(); err != nil {
		t.Fatalf("cordoned worker must allow Offers, got %v", err)
	}
	if err := ClassifyWorker("active", "").CheckResume(false); err == nil {
		t.Fatal("active worker without held agent must reject Resume")
	}
	if err := ClassifyWorker("active", "").CheckResume(true); err != nil {
		t.Fatalf("active worker with held agent must allow Resume, got %v", err)
	}
	if err := ClassifyWorker("draining", "").CheckDelete(false); err == nil {
		t.Fatal("draining worker must reject non-forced Delete")
	}
	if err := ClassifyWorker("draining", "").CheckDelete(true); err != nil {
		t.Fatalf("draining worker must allow forced Delete, got %v", err)
	}
}

func TestEffectiveCapacityStaleInventoryDoesNotLeakBounds(t *testing.T) {
	stale := Inventory{
		CPUm:       8000,
		MemoryMB:   16384,
		ReportedAt: time.Now().Add(-2 * staleInventory),
	}
	b := effectiveCapacity(worker.DefaultConfig(), stale, true)
	if b.invState != InventoryStale || b.invTrusted {
		t.Fatalf("expected stale untrusted inventory, got state=%v trusted=%v", b.invState, b.invTrusted)
	}
	if b.cpu.Known || b.memory.Known {
		t.Fatalf("stale inventory without logical caps must leave cpu/memory bounds unknown: %+v", b)
	}
}
