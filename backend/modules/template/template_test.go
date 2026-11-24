package template

import (
	"testing"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
)

func TestOutputTeamLevelMemoizationAndFastPaths(t *testing.T) {
	teamA := uuid.New()
	teamB := uuid.New()
	actorID := uuid.New()
	otherID := uuid.New()
	pubRev := int32(1)

	var rows []Template
	for i := range 100 {
		tid := teamA
		creator := actorID
		if i%2 == 1 {
			tid = teamB
			creator = otherID
		}
		rows = append(rows, Template{
			ID:         uuid.New(),
			TeamID:     &tid,
			Visibility: "team",
			Enabled:    true,
			Published:  &pubRev,
			CreatedBy:  &creator,
		})
	}
	rows = append(rows, Template{
		ID:         uuid.New(),
		Visibility: "public",
		Enabled:    true,
		Published:  &pubRev,
	})

	run := func(perms []string) (lookups int, insides, writables int) {
		actor := authz.NewPrincipal(actorID, "alice", []string{"role"}, map[string][]string{"role": perms})
		cache := map[uuid.UUID]team.Level{}
		levelOf := func(teamID uuid.UUID) (team.Level, error) {
			if l, ok := cache[teamID]; ok {
				return l, nil
			}
			lookups++
			l := team.Member
			if teamID == teamB {
				l = team.Viewer
			}
			cache[teamID] = l
			return l, nil
		}
		for _, tmpl := range rows {
			v, err := viewWith(actor, tmpl, levelOf)
			if err != nil {
				t.Fatal(err)
			}
			if v == inside {
				insides++
			}
			w, err := writableWith(actor, tmpl, levelOf)
			if err != nil {
				t.Fatal(err)
			}
			if w {
				writables++
			}
		}
		return lookups, insides, writables
	}

	// Regular author: 101 templates across 2 teams -> only 2 lookups total.
	lookups, insides, writables := run([]string{Author})
	if lookups != 2 {
		t.Fatalf("author lookups = %d, want 2", lookups)
	}
	if insides != 100 || writables != 50 {
		t.Fatalf("author insides=%d writables=%d, want 100 and 50", insides, writables)
	}

	// Manage overrides both view and write without any team lookup.
	lookups, insides, writables = run([]string{Manage})
	if lookups != 0 || insides != 101 || writables != 101 {
		t.Fatalf("manage lookups=%d insides=%d writables=%d, want 0, 101, 101", lookups, insides, writables)
	}

	// Read/Review without Author fast-paths both view (inside) and write (false) with 0 lookups.
	lookups, insides, writables = run([]string{Read, Review})
	if lookups != 0 || insides != 101 || writables != 0 {
		t.Fatalf("read/review lookups=%d insides=%d writables=%d, want 0, 101, 0", lookups, insides, writables)
	}
}
