package team

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/team/store"
)

func TestResolveMaxOwnedTeamsPrecedence(t *testing.T) {
	assignedID := uuid.New()
	assignedNilID := uuid.New()
	defaultPersonalID := uuid.New()
	defaultSharedID := uuid.New()
	personalKind := "personal"
	sharedKind := "shared"

	book := buildPlans([]store.TeamPlan{
		{ID: assignedID, Name: "pro", MaxOwnedTeams: new(int32(10))},
		{ID: assignedNilID, Name: "gpu-only", MaxOwnedTeams: nil},
		{ID: defaultPersonalID, Name: "starter", DefaultFor: &personalKind, MaxOwnedTeams: new(int32(5))},
		{ID: defaultSharedID, Name: "shared-default", DefaultFor: &sharedKind, MaxOwnedTeams: new(int32(99))},
	})
	bookNoPersonalDefault := buildPlans([]store.TeamPlan{
		{ID: assignedID, Name: "pro", MaxOwnedTeams: new(int32(10))},
		{ID: assignedNilID, Name: "gpu-only", MaxOwnedTeams: nil},
		{ID: defaultSharedID, Name: "shared-default", DefaultFor: &sharedKind, MaxOwnedTeams: new(int32(99))},
	})
	bookZeroPlan := buildPlans([]store.TeamPlan{
		{ID: assignedID, Name: "locked", MaxOwnedTeams: new(int32(0))},
		{ID: defaultPersonalID, Name: "starter", DefaultFor: &personalKind, MaxOwnedTeams: new(int32(5))},
	})

	cases := []struct {
		name       string
		book       plans
		custom     *int32
		planID     *uuid.UUID
		fallback   int
		wantLimit  int
		wantSource string
	}{
		{
			name:       "custom override wins over assigned and default plans",
			book:       book,
			custom:     new(int32(2)),
			planID:     &assignedID,
			fallback:   3,
			wantLimit:  2,
			wantSource: "custom",
		},
		{
			name:       "explicit zero custom override wins over plan",
			book:       book,
			custom:     new(int32(0)),
			planID:     &assignedID,
			fallback:   3,
			wantLimit:  0,
			wantSource: "custom",
		},
		{
			name:       "assigned plan wins over default personal plan",
			book:       book,
			planID:     &assignedID,
			fallback:   3,
			wantLimit:  10,
			wantSource: "plan",
		},
		{
			name:       "explicit zero on assigned plan wins over default personal plan",
			book:       bookZeroPlan,
			planID:     &assignedID,
			fallback:   3,
			wantLimit:  0,
			wantSource: "plan",
		},
		{
			name:       "assigned plan with null inherits default personal plan",
			book:       book,
			planID:     &assignedNilID,
			fallback:   3,
			wantLimit:  5,
			wantSource: "plan",
		},
		{
			name:       "no assigned plan uses default personal plan and ignores shared default",
			book:       book,
			fallback:   3,
			wantLimit:  5,
			wantSource: "plan",
		},
		{
			name:       "assigned plan with null and no default personal plan uses platform default",
			book:       bookNoPersonalDefault,
			planID:     &assignedNilID,
			fallback:   3,
			wantLimit:  3,
			wantSource: "default",
		},
		{
			name:       "empty plans uses platform default",
			book:       buildPlans(nil),
			fallback:   7,
			wantLimit:  7,
			wantSource: "default",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotLimit, gotSource := resolveMaxOwnedTeams(tc.book, tc.custom, tc.planID, tc.fallback)
			if gotLimit != tc.wantLimit || gotSource != tc.wantSource {
				t.Fatalf("resolveMaxOwnedTeams = (%d, %q), want (%d, %q)", gotLimit, gotSource, tc.wantLimit, tc.wantSource)
			}
		})
	}
}

func TestIntPtrConversions(t *testing.T) {
	if toInt32Ptr(nil) != nil {
		t.Fatal("expected nil for toInt32Ptr(nil)")
	}
	if toIntPtr(nil) != nil {
		t.Fatal("expected nil for toIntPtr(nil)")
	}
	v32 := toInt32Ptr(new(4))
	if v32 == nil || *v32 != 4 {
		t.Fatalf("toInt32Ptr(4) = %v", v32)
	}
	v := toIntPtr(v32)
	if v == nil || *v != 4 {
		t.Fatalf("toIntPtr(4) = %v", v)
	}
}

func TestMaxOwnedTeamsMigrationAndQueries(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool, _ := openTestPool(t)
	ctx := t.Context()

	_, err := pool.Exec(ctx, `
		CREATE FUNCTION touch_updated_at() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN NEW.updated_at := now(); RETURN NEW; END;
		$$;
		CREATE TABLE users (
			id uuid DEFAULT gen_random_uuid() PRIMARY KEY,
			username varchar(64) NOT NULL DEFAULT '',
			display_name varchar(128) NOT NULL DEFAULT '',
			email varchar(254),
			status varchar(16) NOT NULL DEFAULT 'active',
			avatar_version int NOT NULL DEFAULT 0
		);
		CREATE TABLE settings (
			name varchar(64) PRIMARY KEY,
			value jsonb DEFAULT '{}' NOT NULL,
			updated_at timestamptz DEFAULT now() NOT NULL
		);
	`)
	if err != nil {
		t.Fatalf("setup prereqs: %v", err)
	}
	for _, f := range []string{
		"00001_team.sql",
		"00002_credit_state.sql",
		"00003_invitations.sql",
		"00004_member_quota.sql",
		"00005_plans.sql",
		"00006_balance_and_indexes.sql",
		"00007_max_owned_teams.sql",
		"00008_credit_expiry.sql",
		"00009_billing_v2.sql",
		"00010_plan_unification.sql",
		"00011_indexes_and_metering.sql",
		"00012_billing_checkpoints.sql",
	} {
		execMigration(t, pool, f)
	}

	var aliceID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (username) VALUES ('alice') RETURNING id`).Scan(&aliceID); err != nil {
		t.Fatal(err)
	}
	q := store.New(pool)
	personal, err := q.CreateTeam(ctx, store.CreateTeamParams{Name: "alice", PersonalUserID: &aliceID})
	if err != nil {
		t.Fatal(err)
	}

	// Plans store and update max_owned_teams, and CHECK rejects negative values.
	personalKind := "personal"
	starter, err := q.CreatePlan(ctx, store.CreatePlanParams{
		Name: "starter", DefaultFor: &personalKind, MaxOwnedTeams: new(int32(5)),
	})
	if err != nil || starter.MaxOwnedTeams == nil || *starter.MaxOwnedTeams != 5 {
		t.Fatalf("CreatePlan = (%+v, %v), want max_owned_teams=5", starter, err)
	}
	if _, err := q.CreatePlan(ctx, store.CreatePlanParams{Name: "bad", MaxOwnedTeams: new(int32(-1))}); err == nil {
		t.Fatal("expected CHECK violation for negative plan max_owned_teams")
	}

	// Quota request can carry only max_owned_teams (quota NULL), and CHECK enforces >= 0.
	reqRow, err := q.CreateRequest(ctx, store.CreateRequestParams{
		TeamID: personal.ID, Kind: "quota", MaxOwnedTeams: new(int32(8)),
		Reason: "need more project teams", RequestedBy: &aliceID, RequestedByName: "alice",
	})
	if err != nil || reqRow.MaxOwnedTeams == nil || *reqRow.MaxOwnedTeams != 8 {
		t.Fatalf("CreateRequest = (%+v, %v), want max_owned_teams=8", reqRow, err)
	}
	if _, err := q.CreateRequest(ctx, store.CreateRequestParams{
		TeamID: personal.ID, Kind: "quota",
		Reason: "empty", RequestedBy: &aliceID, RequestedByName: "alice",
	}); err == nil {
		t.Fatal("expected CHECK violation for quota request with both quota and max_owned_teams NULL")
	}

	// Verify effectiveMaxOwnedTeams precedence via DB.
	st := settings.NewStore(pool, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	teams := &Teams{d: &module.Deps{Pool: pool, Settings: st}}

	limit, source, err := teams.effectiveMaxOwnedTeams(ctx, pool, aliceID)
	if err != nil || limit != 5 || source != "plan" {
		t.Fatalf("from default personal plan = (%d, %q, %v), want (5, plan, nil)", limit, source, err)
	}

	// Approving the quota request sets personal team's custom override.
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		_, _, _, err := teams.grantRequest(ctx, tx, nil, personal, reqRow, "", ExpirySpec{})
		return err
	}); err != nil {
		t.Fatalf("grantRequest: %v", err)
	}
	limit, source, err = teams.effectiveMaxOwnedTeams(ctx, pool, aliceID)
	if err != nil || limit != 8 || source != "custom" {
		t.Fatalf("after grantRequest = (%d, %q, %v), want (8, custom, nil)", limit, source, err)
	}

	// Clearing custom override falls back cleanly to default personal plan.
	if err := q.SetTeamMaxOwnedTeams(ctx, store.SetTeamMaxOwnedTeamsParams{ID: personal.ID, MaxOwnedTeams: nil}); err != nil {
		t.Fatal(err)
	}
	limit, source, err = teams.effectiveMaxOwnedTeams(ctx, pool, aliceID)
	if err != nil || limit != 5 || source != "plan" {
		t.Fatalf("after clearing override = (%d, %q, %v), want (5, plan, nil)", limit, source, err)
	}

	// Verify Down + Up migration symmetry.
	if _, err := pool.Exec(ctx, `DELETE FROM team_requests`); err != nil {
		t.Fatal(err)
	}
	raw, err := migrations.ReadFile("migrations/00007_max_owned_teams.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, down, ok := strings.Cut(string(raw), "-- +goose Down")
	if !ok {
		t.Fatal("missing -- +goose Down in 00007_max_owned_teams.sql")
	}
	if _, err := pool.Exec(ctx, down); err != nil {
		t.Fatalf("goose Down 00007 failed: %v", err)
	}
	execMigration(t, pool, "00007_max_owned_teams.sql")
}
