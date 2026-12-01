package ownership

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
)

func TestRegistrySettle(t *testing.T) {
	t.Parallel()
	var reg Registry
	reg.AddSettlement(nil)
	reg.AddSettlement(func(_ context.Context, _ *db.Tx, _ uuid.UUID, _ time.Time) (map[string]float64, error) {
		return map[string]float64{"cpu_m": 1500, "memory_mb": 2048}, nil
	})
	reg.AddSettlement(func(_ context.Context, _ *db.Tx, _ uuid.UUID, _ time.Time) (map[string]float64, error) {
		return map[string]float64{"cpu_m": 500, "network_bps": 12.5}, nil
	})

	got, err := reg.Settle(context.Background(), nil, uuid.New(), time.Now())
	if err != nil {
		t.Fatalf("Settle returned error: %v", err)
	}
	if got["cpu_m"] != 2000 || got["memory_mb"] != 2048 || got["network_bps"] != 12.5 {
		t.Fatalf("unexpected settlement totals: %v", got)
	}

	boom := errors.New("db failed")
	reg.AddSettlement(func(_ context.Context, _ *db.Tx, _ uuid.UUID, _ time.Time) (map[string]float64, error) {
		return nil, boom
	})
	if _, err := reg.Settle(context.Background(), nil, uuid.New(), time.Now()); !errors.Is(err, boom) {
		t.Fatalf("Settle error = %v, want %v", err, boom)
	}
}
