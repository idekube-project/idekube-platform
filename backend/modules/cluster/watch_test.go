package cluster

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestIdleCacheDeduplicatesByTeamAndRespectsPerClusterTimeout(t *testing.T) {
	teamA := uuid.New()
	teamB := uuid.New()

	calls := map[uuid.UUID]int{}
	failTeam := uuid.New()
	failOnce := true

	resolve := idleCache(func(teamID uuid.UUID) (time.Duration, error) {
		calls[teamID]++
		switch teamID {
		case teamA:
			return 10 * time.Minute, nil
		case teamB:
			return 0, nil
		case failTeam:
			if failOnce {
				failOnce = false
				return 0, errors.New("db error")
			}
			return 5 * time.Minute, nil
		}
		return 0, nil
	})

	cases := []struct {
		team    uuid.UUID
		timeout int32
		want    time.Duration
	}{
		{teamA, 300, 5 * time.Minute},
		{teamA, 900, 10 * time.Minute},
		{teamA, 0, 10 * time.Minute},
		{teamB, 0, 0},
		{teamB, 120, 2 * time.Minute},
	}
	for _, tc := range cases {
		got, err := resolve(tc.team, tc.timeout)
		if err != nil {
			t.Fatalf("resolve(%v, %d): %v", tc.team, tc.timeout, err)
		}
		if got != tc.want {
			t.Fatalf("resolve(%v, %d) = %v, want %v", tc.team, tc.timeout, got, tc.want)
		}
	}
	if calls[teamA] != 1 || calls[teamB] != 1 {
		t.Fatalf("unexpected lookup counts: teamA=%d teamB=%d, want 1 each", calls[teamA], calls[teamB])
	}

	if _, err := resolve(failTeam, 60); err == nil {
		t.Fatal("expected initial error for failTeam")
	}
	got, err := resolve(failTeam, 600)
	if err != nil {
		t.Fatalf("retry for failTeam failed: %v", err)
	}
	if got != 5*time.Minute || calls[failTeam] != 2 {
		t.Fatalf("failTeam retry got=%v calls=%d, want 5m and 2", got, calls[failTeam])
	}
}
