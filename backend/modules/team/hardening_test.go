package team

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/core/ownership"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/job"
	"github.com/idekube-project/idekube-platform/backend/modules/team/store"
	userstore "github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

func TestInvitationNoticeSealsAndOpensToken(t *testing.T) {
	prevSigner := security.NewSigner("previous-secret-key-at-least-32-bytes!!")
	curSigner := security.NewSigner("current-secret-key-at-least-32-bytes!!!", "previous-secret-key-at-least-32-bytes!!")
	teams := &Teams{d: &module.Deps{Signer: curSigner}}

	rawToken := security.Token(32)
	sealedCurrent := base64.StdEncoding.EncodeToString(curSigner.Seal([]byte(rawToken)))
	sealedPrev := base64.StdEncoding.EncodeToString(prevSigner.Seal([]byte(rawToken)))

	// Current key unseals cleanly.
	got, err := teams.invited(t.Context(), nil, events.Event{
		Detail: map[string]any{
			"name": "lab", "role": "member", "inviter": "alice",
			"address": "dave@example.org", "locale": "en", "token_sealed": sealedCurrent,
		},
	})
	if err != nil {
		t.Fatalf("invited current key: %v", err)
	}
	if got.Link != "/invitations#"+rawToken {
		t.Fatalf("link = %q, want /invitations#%s", got.Link, rawToken)
	}
	if len(got.Addresses) != 1 || got.Addresses[0] != "dave@example.org" {
		t.Fatalf("addresses = %v", got.Addresses)
	}

	// Previous key unseals cleanly across secret rotation.
	gotPrev, err := teams.invited(t.Context(), nil, events.Event{
		Detail: map[string]any{
			"name": "lab", "role": "member", "inviter": "alice",
			"address": "dave@example.org", "locale": "en", "token_sealed": sealedPrev,
		},
	})
	if err != nil || gotPrev.Link != "/invitations#"+rawToken {
		t.Fatalf("invited previous key = (%+v, %v)", gotPrev, err)
	}

	// Dual-write event prefers token_sealed over plaintext token.
	gotBoth, err := teams.invited(t.Context(), nil, events.Event{
		Detail: map[string]any{
			"name": "lab", "role": "member", "inviter": "alice",
			"address": "dave@example.org", "locale": "en",
			"token_sealed": sealedCurrent,
			"token":        "legacy-ignored",
		},
	})
	if err != nil || gotBoth.Link != "/invitations#"+rawToken {
		t.Fatalf("invited dual-write = (%+v, %v), want token_sealed preferred", gotBoth, err)
	}

	// Rolling-upgrade legacy plaintext fallback still works.
	gotLegacy, err := teams.invited(t.Context(), nil, events.Event{
		Detail: map[string]any{
			"name": "lab", "role": "member", "inviter": "alice",
			"address": "dave@example.org", "locale": "en", "token": rawToken,
		},
	})
	if err != nil || gotLegacy.Link != "/invitations#"+rawToken {
		t.Fatalf("invited legacy = (%+v, %v)", gotLegacy, err)
	}

	// Tampered ciphertext returns a permanent error.
	errs := apierr.NewErrors()
	_, badErr := teams.invited(t.Context(), nil, events.Event{
		Detail: map[string]any{
			"address": "dave@example.org", "token_sealed": base64.StdEncoding.EncodeToString([]byte("tampered")),
		},
	})
	if badErr == nil || !errs.Classify(badErr).Permanent {
		t.Fatalf("expected permanent error for tampered token_sealed, got %v", badErr)
	}
}

func TestInvitationSealPayloadAndConcurrentSingleUseRace(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := setupTeamTestDB(t)
	ctx := t.Context()

	// Add columns user.Get reads from users plus audit_logs for Audit.Record.
	if _, err := pool.Exec(ctx, `
		ALTER TABLE users
			ADD COLUMN IF NOT EXISTS password_hash text,
			ADD COLUMN IF NOT EXISTS last_login_at timestamptz,
			ADD COLUMN IF NOT EXISTS created_at timestamptz NOT NULL DEFAULT now(),
			ADD COLUMN IF NOT EXISTS updated_at timestamptz NOT NULL DEFAULT now(),
			ADD COLUMN IF NOT EXISTS totp_secret bytea,
			ADD COLUMN IF NOT EXISTS locale varchar(16) NOT NULL DEFAULT 'en',
			ADD COLUMN IF NOT EXISTS tags text[] NOT NULL DEFAULT '{}',
			ADD COLUMN IF NOT EXISTS note text NOT NULL DEFAULT '',
			ADD COLUMN IF NOT EXISTS credentials_version bigint NOT NULL DEFAULT 1,
			ADD COLUMN IF NOT EXISTS source varchar(32) NOT NULL DEFAULT 'local';
		CREATE TABLE IF NOT EXISTS audit_logs (
			id bigint GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
			at timestamptz DEFAULT now() NOT NULL,
			actor_id uuid,
			actor_name varchar(128) DEFAULT '' NOT NULL,
			impersonator_id uuid,
			impersonator_name varchar(128) DEFAULT '' NOT NULL,
			action varchar(64) NOT NULL,
			target varchar(128) DEFAULT '' NOT NULL,
			ip varchar(64) DEFAULT '' NOT NULL,
			detail jsonb DEFAULT '{}' NOT NULL,
			request_id text NOT NULL DEFAULT '',
			trace_id text NOT NULL DEFAULT '',
			team_id uuid,
			actor_client_id text NOT NULL DEFAULT '',
			end_user_subject text NOT NULL DEFAULT ''
		);
	`); err != nil {
		t.Fatalf("extend test schema: %v", err)
	}

	st := settings.NewStore(pool, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	if err := st.Register(BillingSection); err != nil {
		t.Fatal(err)
	}
	if err := st.Register(jobs.Section); err != nil {
		t.Fatal(err)
	}
	if err := st.Reload(ctx); err != nil {
		t.Fatal(err)
	}

	signer := security.NewSigner("test-invitation-secret-key-32-bytes!!")
	runner := jobs.New(pool, st, nil, "test")
	ev := events.New(runner)
	aud := audit.New(ev)
	noticesReg := &notice.Registry{}
	noticesReg.Delivered(func(context.Context, notice.Kind, events.Event, notice.Notice) error { return nil }, func(string) bool { return true })
	if err := ev.Declare("team", []string{"team.invite", "team.invitation_accept"}, []string{"team.invited"}); err != nil {
		t.Fatal(err)
	}
	runner.Register(ev.Subscribe("notice", events.Handler{
		On:  "team.invited",
		Run: func(context.Context, events.Event) error { return nil },
	}))

	teams := &Teams{d: &module.Deps{
		Pool:     pool,
		Settings: st,
		Events:   ev,
		Audit:    aud,
		Jobs:     runner,
		Notices:  noticesReg,
		Signer:   signer,
	}}

	var aliceID, bobID, carolID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, locale) VALUES ('alice', 'en') RETURNING id`).Scan(&aliceID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, locale) VALUES ('bob', 'en') RETURNING id`).Scan(&bobID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, locale) VALUES ('carol', 'en') RETURNING id`).Scan(&carolID); err != nil {
		t.Fatal(err)
	}
	alice := &authz.Principal{ID: aliceID, Username: "alice"}
	bob := &authz.Principal{ID: bobID, Username: "bob"}
	carol := &authz.Principal{ID: carolID, Username: "carol"}

	var lab store.Team
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		var err error
		lab, err = teams.Create(ctx, tx, "lab", "", aliceID)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Invite by email: jobs.payload stores ONLY token_sealed (never plaintext token),
	// token_sealed is preferred on read (with legacy token fallback), and GET /v1/jobs redacts it.
	var inv InvitationOut
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		var err error
		inv, err = teams.invite(ctx, tx, alice, lab.ID, InvitationCreate{Email: "guest@example.org", Role: "admin"})
		return err
	}); err != nil {
		t.Fatalf("invite by email: %v", err)
	}
	var jobPayload []byte
	if err := pool.QueryRow(ctx, `SELECT payload FROM jobs WHERE kind = 'notice.on.team.invited' ORDER BY id DESC LIMIT 1`).Scan(&jobPayload); err != nil {
		t.Fatalf("read enqueued invitation job payload: %v", err)
	}
	var parsedEvent events.Event
	if err := json.Unmarshal(jobPayload, &parsedEvent); err != nil {
		t.Fatalf("unmarshal job payload: %v", err)
	}
	sealedB64, ok := parsedEvent.Detail["token_sealed"].(string)
	if !ok || sealedB64 == "" {
		t.Fatalf("expected non-empty token_sealed in jobs.payload: %s", string(jobPayload))
	}
	if _, hasPlain := parsedEvent.Detail["token"]; hasPlain {
		t.Fatalf("plaintext 'token' must not be stored in jobs.payload: %s", string(jobPayload))
	}
	builtNotice, err := teams.invited(ctx, pool, parsedEvent)
	if err != nil {
		t.Fatalf("teams.invited unseal: %v", err)
	}
	plainToken, ok := strings.CutPrefix(builtNotice.Link, "/invitations#")
	if !ok || plainToken == "" {
		t.Fatalf("unexpected notice link: %q", builtNotice.Link)
	}
	if strings.Contains(string(jobPayload), plainToken) {
		t.Fatalf("plaintext token leaked into jobs.payload: %s", string(jobPayload))
	}
	// Verify token_sealed is preferred when both fields are present, and legacy "token" still works.
	preferredEvent := parsedEvent
	preferredEvent.Detail = map[string]any{
		"address":      parsedEvent.Detail["address"],
		"locale":       parsedEvent.Detail["locale"],
		"name":         parsedEvent.Detail["name"],
		"role":         parsedEvent.Detail["role"],
		"inviter":      parsedEvent.Detail["inviter"],
		"token_sealed": sealedB64,
		"token":        "legacy-ignored",
	}
	preferredNotice, err := teams.invited(ctx, pool, preferredEvent)
	if err != nil || preferredNotice.Link != "/invitations#"+plainToken {
		t.Fatalf("expected token_sealed preferred on read, got (%+v, %v)", preferredNotice, err)
	}
	legacyEvent := parsedEvent
	legacyEvent.Detail = map[string]any{
		"address": parsedEvent.Detail["address"],
		"locale":  parsedEvent.Detail["locale"],
		"name":    parsedEvent.Detail["name"],
		"role":    parsedEvent.Detail["role"],
		"inviter": parsedEvent.Detail["inviter"],
		"token":   "legacy-only-token",
	}
	legacyNotice, err := teams.invited(ctx, pool, legacyEvent)
	if err != nil || legacyNotice.Link != "/invitations#legacy-only-token" {
		t.Fatalf("expected legacy token fallback on read, got (%+v, %v)", legacyNotice, err)
	}
	// Verify GET /v1/jobs redacts token_sealed and never leaks token material.
	jobAPI := api.New(pool, st, apierr.NewErrors(), "test")
	adminPrincipal := authz.NewPrincipal(aliceID, "alice", []string{"job_reader"}, map[string][]string{"job_reader": {job.Read}})
	jobAPI.Authenticate(func(context.Context, db.DBTX, string) (*authz.Principal, error) {
		return adminPrincipal, nil
	})
	job.New(&module.Deps{Pool: pool, Jobs: runner}).Module().Routes(jobAPI)
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/jobs?kind=notice.on.team.invited", nil)
	req.Header.Set("Authorization", "Bearer test")
	rec := httptest.NewRecorder()
	jobAPI.Mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/jobs = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), plainToken) || strings.Contains(rec.Body.String(), sealedB64) {
		t.Fatalf("GET /v1/jobs leaked invitation token material: %s", rec.Body.String())
	}
	var jobPage struct {
		Items []struct {
			Payload map[string]any `json:"payload"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &jobPage); err != nil || len(jobPage.Items) == 0 {
		t.Fatalf("unmarshal GET /v1/jobs (%v): %s", err, rec.Body.String())
	}
	redactedDetail := jobPage.Items[0].Payload["detail"].(map[string]any)
	if redactedDetail["token_sealed"] != "[REDACTED]" {
		t.Fatalf("GET /v1/jobs did not redact token_sealed: %+v", redactedDetail)
	}
	if _, hasPlain := redactedDetail["token"]; hasPlain {
		t.Fatalf("GET /v1/jobs unexpectedly contained plaintext token key: %+v", redactedDetail)
	}
	var storedHash []byte
	if err := pool.QueryRow(ctx, `SELECT token_hash FROM team_invitations WHERE id = $1`, inv.ID).Scan(&storedHash); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(storedHash, security.Digest(plainToken)) {
		t.Fatalf("unsealed token digest mismatch")
	}

	// 2. Concurrent single-use race: bob and carol both pass open() BEFORE either
	// runs accept(). Exactly one joins; the other fails with 404 invitation_gone.
	ready := make(chan struct{}, 2)
	goSignal := make(chan struct{})
	results := make(chan error, 2)
	attempt := func(actor *authz.Principal) {
		err := db.In(ctx, pool, func(tx *db.Tx) error {
			found, err := open(ctx, tx, nil, plainToken)
			if err != nil {
				return err
			}
			ready <- struct{}{}
			<-goSignal
			return teams.accept(ctx, tx, actor, found)
		})
		results <- err
	}
	go attempt(bob)
	go attempt(carol)
	<-ready
	<-ready
	close(goSignal)

	var successes, goneErrors int
	for range 2 {
		err := <-results
		if err == nil {
			successes++
			continue
		}
		var aerr *apierr.Error
		if errors.As(err, &aerr) && aerr.Code == "invitation_gone" {
			goneErrors++
			continue
		}
		t.Fatalf("unexpected concurrent accept error: %v", err)
	}
	if successes != 1 || goneErrors != 1 {
		t.Fatalf("concurrent accept outcomes: successes=%d invitation_gone=%d; want 1 and 1", successes, goneErrors)
	}
	members, err := store.New(pool).CountAllMembers(ctx, lab.ID)
	if err != nil || members != 2 {
		t.Fatalf("member count after concurrent accept = %d (err=%v); want 2 (alice + 1 winner)", members, err)
	}
}

func TestMeterIdleCadenceWakePlanCacheAndNoDeadlock(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := setupTeamTestDB(t)
	ctx := t.Context()

	st := settings.NewStore(pool, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	if err := st.Register(BillingSection); err != nil {
		t.Fatal(err)
	}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		_, err := st.Update(ctx, tx, "billing", settings.Doc{
			"enforce": true,
			"prices":  map[string]any{"cpu_core": 4},
			"team_policy": map[string]any{
				"allowances": []any{map[string]any{"period": "day", "credits": 1}},
				"limits":     []any{},
			},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Reload(ctx); err != nil {
		t.Fatal(err)
	}

	var clockMu sync.Mutex
	curTime := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	getTime := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		curTime = curTime.Add(d)
		clockMu.Unlock()
	}

	q := store.New(pool)
	tActive, err := q.CreateTeam(ctx, store.CreateTeamParams{Name: "active"})
	if err != nil {
		t.Fatal(err)
	}
	tIdle, err := q.CreateTeam(ctx, store.CreateTeamParams{Name: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	tStarting, err := q.CreateTeam(ctx, store.CreateTeamParams{Name: "starting"})
	if err != nil {
		t.Fatal(err)
	}
	// Fund all three so Enforce doesn't mark them exhausted.
	for _, id := range []uuid.UUID{tActive.ID, tIdle.ID, tStarting.ID} {
		if _, err := q.AddCredit(ctx, store.AddCreditParams{
			TeamID: id, At: getTime(), Kind: "grant", Amount: 50000, ActorName: "system",
		}); err != nil {
			t.Fatal(err)
		}
	}

	var idleBillableCalls atomic.Int32
	own := &ownership.Registry{}
	own.Add(
		func(_ context.Context, _ *db.Tx, teamID uuid.UUID, _ *uuid.UUID) (map[string]int64, error) {
			if teamID == tStarting.ID {
				return map[string]int64{"cpu_m": 1000}, nil
			}
			return map[string]int64{}, nil
		},
		func(_ context.Context, _ *db.Tx, teamID uuid.UUID, _ *uuid.UUID) (map[string]int64, error) {
			if teamID == tActive.ID {
				return map[string]int64{"cpu_m": 1000}, nil
			}
			if teamID == tIdle.ID {
				idleBillableCalls.Add(1)
			}
			return map[string]int64{}, nil
		},
		nil, nil,
	)

	ev := events.New(nil)
	if err := ev.Declare("team", nil, []string{"team.credit_low", "team.credit_exhausted", "team.credit_frozen"}); err != nil {
		t.Fatal(err)
	}

	var planLoads atomic.Int32
	teams := &Teams{
		d: &module.Deps{
			Pool:      pool,
			Settings:  st,
			Ownership: own,
			Events:    ev,
		},
		clock: getTime,
	}
	teams.planCache.now = getTime
	teams.planCache.load = func(ctx context.Context, dbtx db.DBTX) ([]store.TeamPlan, error) {
		planLoads.Add(1)
		return store.New(dbtx).AllPlans(ctx)
	}

	// Set all teams due at t0 - 1m.
	if _, err := pool.Exec(ctx, `UPDATE teams SET metered_at = $1`, getTime().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	n, _, err := teams.meterBatch(ctx, time.Minute)
	if err != nil || n != 3 {
		t.Fatalf("first meterBatch = (%d, %v), want (3, nil)", n, err)
	}
	if loads := planLoads.Load(); loads != 1 {
		t.Fatalf("planCache loaded %d times on first meterBatch, want 1", loads)
	}

	gotActive, _ := q.GetTeam(ctx, tActive.ID)
	gotIdle, _ := q.GetTeam(ctx, tIdle.ID)
	gotStarting, _ := q.GetTeam(ctx, tStarting.ID)
	if gotActive.MeteredIdle || !gotIdle.MeteredIdle || gotStarting.MeteredIdle {
		t.Fatalf("metered_idle flags = active:%v idle:%v starting:%v; want false, true, false",
			gotActive.MeteredIdle, gotIdle.MeteredIdle, gotStarting.MeteredIdle)
	}

	// Advance 1 minute: active and starting are metered, idle is SKIPPED completely.
	advance(time.Minute)
	beforeIdleCalls := idleBillableCalls.Load()
	n, _, err = teams.meterBatch(ctx, time.Minute)
	if err != nil || n != 2 {
		t.Fatalf("second meterBatch = (%d, %v), want (2, nil)", n, err)
	}
	if idleBillableCalls.Load() != beforeIdleCalls {
		t.Fatalf("idle team was metered on 1m tick: billable calls went %d -> %d", beforeIdleCalls, idleBillableCalls.Load())
	}
	// 60s > planCacheTTL (30s) so one refresh is expected, NOT one per team.
	if loads := planLoads.Load(); loads != 2 {
		t.Fatalf("planCache loads after 2nd meterBatch = %d, want 2", loads)
	}
	// Another tick within 30s TTL hits planCache with zero extra DB loads.
	advance(10 * time.Second)
	if _, err := pool.Exec(ctx, `UPDATE teams SET metered_at = $1 WHERE id = $2`, getTime().Add(-time.Minute), tActive.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := teams.meterBatch(ctx, time.Minute); err != nil {
		t.Fatal(err)
	}
	if loads := planLoads.Load(); loads != 2 {
		t.Fatalf("planCache bypassed within TTL: loads=%d, want 2", loads)
	}

	// Admit on the idle team wakes it immediately so the next 1m tick meters it.
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		locked, err := teams.Lock(ctx, tx, tIdle.ID)
		if err != nil {
			return err
		}
		return teams.Admit(ctx, tx, locked, nil, true, Delta{Dimension: "cpu_m", N: 1000})
	}); err != nil {
		t.Fatalf("Admit on idle team: %v", err)
	}
	woken, _ := q.GetTeam(ctx, tIdle.ID)
	if woken.MeteredIdle {
		t.Fatal("expected Admit to clear metered_idle")
	}

	// Concurrent Meter + Allowances across 30 teams with reversed metered_at vs id
	// order must complete with zero PostgreSQL deadlocks (40P01).
	for i := range 30 {
		tm, err := q.CreateTeam(ctx, store.CreateTeamParams{Name: fmt.Sprintf("team-%02d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := q.AddCredit(ctx, store.AddCreditParams{
			TeamID: tm.ID, At: getTime(), Kind: "grant", Amount: 50000, ActorName: "system",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `
		WITH ranked AS (
			SELECT id, row_number() OVER (ORDER BY id DESC) AS rn FROM teams
		)
		UPDATE teams t
		SET metered_at = $1::timestamptz - make_interval(secs => (60 + ranked.rn)::float8), metered_idle = false
		FROM ranked WHERE t.id = ranked.id
	`, getTime()); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	wg.Go(func() { errCh <- teams.Meter(ctx, &jobs.Job{}) })
	wg.Go(func() { errCh <- teams.Allowances(ctx, &jobs.Job{}) })
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("concurrent Meter/Allowances failed (deadlock?): %v", err)
		}
	}
}

func TestInitialCreditsGrantedOnlyOnPersonalTeam(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := setupTeamTestDB(t)
	ctx := t.Context()

	st := settings.NewStore(pool, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	if err := st.Register(BillingSection); err != nil {
		t.Fatal(err)
	}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		_, err := st.Update(ctx, tx, "billing", settings.Doc{"initial_credits": 10})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Reload(ctx); err != nil {
		t.Fatal(err)
	}

	teams := &Teams{d: &module.Deps{Pool: pool, Settings: st}}
	var aliceID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (username) VALUES ('alice') RETURNING id`).Scan(&aliceID); err != nil {
		t.Fatal(err)
	}

	var shared store.Team
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		if err := teams.createPersonal(ctx, tx, userstore.User{ID: aliceID, Username: "alice"}); err != nil {
			return err
		}
		var err error
		shared, err = teams.Create(ctx, tx, "farm-attempt", "", aliceID)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	q := store.New(pool)
	personal, err := q.PersonalTeam(ctx, &aliceID)
	if err != nil {
		t.Fatal(err)
	}
	if bal, err := q.Balance(ctx, personal.ID); err != nil || bal != 10000 {
		t.Fatalf("personal balance = %d (err=%v), want 10000", bal, err)
	}
	if bal, err := q.Balance(ctx, shared.ID); err != nil || bal != 0 {
		t.Fatalf("shared team balance = %d (err=%v), want 0 (no initial_credits farming)", bal, err)
	}
}

func TestListMembersPaginationAndUsageShortCircuit(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := setupTeamTestDB(t)
	ctx := t.Context()

	q := store.New(pool)
	var ownerID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, display_name) VALUES ('owner', 'Owner') RETURNING id`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	lab, err := q.CreateTeam(ctx, store.CreateTeamParams{Name: "big-class"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.AddMember(ctx, store.AddMemberParams{TeamID: lab.ID, UserID: ownerID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		var uid uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO users (username, display_name) VALUES ($1, $1) RETURNING id`,
			fmt.Sprintf("student-%02d", i)).Scan(&uid); err != nil {
			t.Fatal(err)
		}
		if err := q.AddMember(ctx, store.AddMemberParams{TeamID: lab.ID, UserID: uid, Role: "member"}); err != nil {
			t.Fatal(err)
		}
	}

	var ownerHasResources atomic.Bool
	var teamCalls, memberCalls atomic.Int32
	own := &ownership.Registry{}
	own.Add(
		func(_ context.Context, _ *db.Tx, _ uuid.UUID, creator *uuid.UUID) (map[string]int64, error) {
			if creator == nil {
				teamCalls.Add(1)
				if ownerHasResources.Load() {
					return map[string]int64{"workspaces": 2, "storage_mb": 1024}, nil
				}
				return map[string]int64{}, nil
			}
			memberCalls.Add(1)
			if *creator == ownerID && ownerHasResources.Load() {
				return map[string]int64{"workspaces": 2, "storage_mb": 1024}, nil
			}
			return map[string]int64{}, nil
		},
		nil, nil, nil,
	)

	st := settings.NewStore(pool, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	if err := st.Register(BillingSection); err != nil {
		t.Fatal(err)
	}
	if err := st.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	actor := &authz.Principal{ID: ownerID, Username: "owner"}
	a := api.New(pool, st, apierr.NewErrors(), "test")
	a.Authenticate(func(context.Context, db.DBTX, string) (*authz.Principal, error) {
		return actor, nil
	})
	teams := &Teams{d: &module.Deps{Pool: pool, Settings: st, Ownership: own}}
	teams.routes(a)

	get := func(path string) []MemberOut {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer test")
		rec := httptest.NewRecorder()
		a.Mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", path, rec.Code, rec.Body.String())
		}
		var out []MemberOut
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal %s: %v", path, err)
		}
		return out
	}

	// 1. Empty team: 1 team-wide usage call, 0 per-member calls across 6 members.
	page1 := get(fmt.Sprintf("/v1/teams/%s/members?limit=4&offset=0", lab.ID))
	if len(page1) != 4 || page1[0].Username != "owner" {
		t.Fatalf("page1 = %+v", page1)
	}
	if teamCalls.Load() != 1 || memberCalls.Load() != 0 {
		t.Fatalf("empty team usage calls: team=%d member=%d; want 1 and 0", teamCalls.Load(), memberCalls.Load())
	}
	page2 := get(fmt.Sprintf("/v1/teams/%s/members?limit=4&offset=4", lab.ID))
	if len(page2) != 2 {
		t.Fatalf("page2 len = %d, want 2", len(page2))
	}

	// 2. Only owner has resources: stops after checking owner (1 member call, skips 5 students!).
	ownerHasResources.Store(true)
	teamCalls.Store(0)
	memberCalls.Store(0)
	all := get(fmt.Sprintf("/v1/teams/%s/members", lab.ID))
	if len(all) != 6 || all[0].Used.Workspaces != 2 || all[1].Used.Workspaces != 0 {
		t.Fatalf("owner-only usage unexpected: %+v", all)
	}
	if teamCalls.Load() != 1 || memberCalls.Load() != 1 {
		t.Fatalf("early-exit usage calls: team=%d member=%d; want 1 and 1", teamCalls.Load(), memberCalls.Load())
	}

	// 3. include_usage=false makes 0 usage calls.
	teamCalls.Store(0)
	memberCalls.Store(0)
	noUsage := get(fmt.Sprintf("/v1/teams/%s/members?include_usage=false", lab.ID))
	if len(noUsage) != 6 || teamCalls.Load() != 0 || memberCalls.Load() != 0 {
		t.Fatalf("include_usage=false calls: team=%d member=%d", teamCalls.Load(), memberCalls.Load())
	}
}

func TestPruneRetentionJobsAndListPlansCTE(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := setupTeamTestDB(t)
	ctx := t.Context()

	now := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	teams := &Teams{
		d:     &module.Deps{Pool: pool},
		clock: func() time.Time { return now },
	}

	// Verify job priorities and generous timeouts declared on Module().
	jobByName := map[string]jobs.Kind{}
	for _, j := range teams.Module().Jobs {
		jobByName[j.Name] = j
	}
	if jobByName["team.meter"].Priority != jobs.PriorityHigh {
		t.Fatalf("team.meter priority = %d, want %d", jobByName["team.meter"].Priority, jobs.PriorityHigh)
	}
	if jobByName["team.allowances"].Priority != jobs.PriorityHigh {
		t.Fatalf("team.allowances priority = %d, want %d", jobByName["team.allowances"].Priority, jobs.PriorityHigh)
	}
	for _, name := range []string{"team.expire_credits", creditScheduleRunJob, "team.prune"} {
		j, ok := jobByName[name]
		if !ok {
			t.Fatalf("missing job %q", name)
		}
		if j.Priority != jobs.PriorityLow || j.Timeout < 30*time.Minute {
			t.Fatalf("job %s: priority=%d timeout=%v; want PriorityLow and >=30m", name, j.Priority, j.Timeout)
		}
	}
	if jobByName["team.prune"].Every != 24*time.Hour {
		t.Fatalf("team.prune Every = %v, want 24h", jobByName["team.prune"].Every)
	}

	q := store.New(pool)
	var uID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (username) VALUES ('alice') RETURNING id`).Scan(&uID); err != nil {
		t.Fatal(err)
	}
	tm, err := q.CreateTeam(ctx, store.CreateTeamParams{Name: "prune-team"})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := q.CreatePlan(ctx, store.CreatePlanParams{Name: "gold"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SetTeamPlan(ctx, store.SetTeamPlanParams{ID: tm.ID, PlanID: &plan.ID}); err != nil {
		t.Fatal(err)
	}

	// ListPlans + CountPlanTeams deduplicate when team has both baseline plan and active override to same plan.
	if _, err := q.CreatePlanOverride(ctx, store.CreatePlanOverrideParams{
		TeamID: tm.ID, PlanID: &plan.ID, PlanName: plan.Name,
		StartsAt: now.Add(-time.Hour), ExpiresAt: now.Add(24 * time.Hour), CreatedName: "system",
	}); err != nil {
		t.Fatal(err)
	}
	listed, err := q.ListPlans(ctx, now)
	if err != nil || len(listed) != 1 || listed[0].Teams != 1 {
		t.Fatalf("ListPlans = (%+v, %v), want 1 plan with teams=1", listed, err)
	}
	cnt, err := q.CountPlanTeams(ctx, store.CountPlanTeamsParams{At: now, PlanID: &plan.ID})
	if err != nil || cnt != 1 {
		t.Fatalf("CountPlanTeams = (%d, %v), want 1", cnt, err)
	}

	// Seed old (>180d) and recent (<180d) terminal rows + active/pending rows.
	oldAt := now.Add(-200 * 24 * time.Hour)
	recentAt := now.Add(-30 * 24 * time.Hour)

	if _, err := pool.Exec(ctx, `
		INSERT INTO team_requests (team_id, kind, credits, reason, status, requested_by, requested_by_name, decided_at, created_at)
		VALUES
			($1, 'credits', 1000, 'old approved', 'approved', $2, 'alice', $3, $3),
			($1, 'credits', 1000, 'recent rejected', 'rejected', $2, 'alice', $4, $4),
			($1, 'credits', 1000, 'still pending', 'pending', $2, 'alice', NULL, $3)
	`, tm.ID, uID, oldAt, recentAt); err != nil {
		t.Fatalf("seed prune requests: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO team_quota_overrides (team_id, quota, starts_at, expires_at, status, ended_at)
		VALUES
			($1, '{}', $2::timestamptz, $2::timestamptz + interval '1 day', 'expired', $2::timestamptz),
			($1, '{}', $3::timestamptz, $3::timestamptz + interval '1 day', 'revoked', $3::timestamptz),
			($1, '{}', $2::timestamptz, $4::timestamptz, 'active', NULL)
	`, tm.ID, oldAt, recentAt, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("seed prune quota overrides: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO team_plan_overrides (team_id, plan_id, plan_name, starts_at, expires_at, status, ended_at)
		VALUES
			($1, $2, 'gold', $3::timestamptz, $3::timestamptz + interval '1 day', 'expired', $3::timestamptz),
			($1, $2, 'gold', $4::timestamptz, $4::timestamptz + interval '1 day', 'revoked', $4::timestamptz)
	`, tm.ID, plan.ID, oldAt, recentAt); err != nil {
		t.Fatalf("seed prune plan overrides: %v", err)
	}

	job := &jobs.Job{}
	if err := teams.Prune(ctx, job); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	res := job.Result.(map[string]int64)
	if res["quota_overrides"] != 1 || res["plan_overrides"] != 1 || res["requests"] != 1 {
		t.Fatalf("Prune result = %+v, want 1/1/1", res)
	}

	// Verify recent terminal rows and active/pending rows remain untouched.
	var remReq, remQO, remPO int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM team_requests`).Scan(&remReq); err != nil || remReq != 2 {
		t.Fatalf("remaining requests = %d (err=%v), want 2", remReq, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM team_quota_overrides`).Scan(&remQO); err != nil || remQO != 2 {
		t.Fatalf("remaining quota overrides = %d (err=%v), want 2", remQO, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM team_plan_overrides`).Scan(&remPO); err != nil || remPO != 2 {
		t.Fatalf("remaining plan overrides = %d (err=%v), want 2 (1 active + 1 recent revoked)", remPO, err)
	}
}

func TestAdmitReadsPlansOnTxAndDeleteAsRechecksOwnerUnderLock(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	pool := setupTeamTestDB(t)
	ctx := t.Context()

	if _, err := pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS audit_logs (
			id bigint GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
			at timestamptz DEFAULT now() NOT NULL,
			actor_id uuid,
			actor_name varchar(128) DEFAULT '' NOT NULL,
			impersonator_id uuid,
			impersonator_name varchar(128) DEFAULT '' NOT NULL,
			action varchar(64) NOT NULL,
			target varchar(128) DEFAULT '' NOT NULL,
			ip varchar(64) DEFAULT '' NOT NULL,
			detail jsonb DEFAULT '{}' NOT NULL,
			request_id text NOT NULL DEFAULT '',
			trace_id text NOT NULL DEFAULT '',
			team_id uuid,
			actor_client_id text NOT NULL DEFAULT '',
			end_user_subject text NOT NULL DEFAULT ''
		);
	`); err != nil {
		t.Fatal(err)
	}

	st := settings.NewStore(pool, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	if err := st.Register(BillingSection); err != nil {
		t.Fatal(err)
	}
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		_, err := st.Update(ctx, tx, "billing", settings.Doc{"enforce": true})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Reload(ctx); err != nil {
		t.Fatal(err)
	}

	own := &ownership.Registry{}
	own.Add(
		func(context.Context, *db.Tx, uuid.UUID, *uuid.UUID) (map[string]int64, error) {
			return map[string]int64{}, nil
		},
		nil,
		func(context.Context, *db.Tx, uuid.UUID) error { return nil },
		nil,
	)
	ev := events.New(nil)
	if err := ev.Declare("team", []string{"team.delete"}, nil); err != nil {
		t.Fatal(err)
	}
	teams := &Teams{d: &module.Deps{
		Pool:      pool,
		Settings:  st,
		Ownership: own,
		Events:    ev,
		Audit:     audit.New(ev),
	}}

	q := store.New(pool)
	var aliceID, bobID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (username) VALUES ('alice') RETURNING id`).Scan(&aliceID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (username) VALUES ('bob') RETURNING id`).Scan(&bobID); err != nil {
		t.Fatal(err)
	}
	alice := &authz.Principal{ID: aliceID, Username: "alice"}

	// 1. Seed a generous plan (10 workspaces, no spending limit) and warm planCache.
	generousQuota, _ := json.Marshal(Quota{Workspaces: 10, CPUm: 8000, MemoryMB: 16384})
	generousPolicy, _ := json.Marshal(Policy{Allowances: []Allowance{}, Limits: []Limit{}})
	plan, err := q.CreatePlan(ctx, store.CreatePlanParams{
		Name: "starter", Quota: generousQuota, CreditPolicy: generousPolicy,
	})
	if err != nil {
		t.Fatal(err)
	}
	tm, err := q.CreateTeam(ctx, store.CreateTeamParams{Name: "research"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SetTeamPlan(ctx, store.SetTeamPlanParams{ID: tm.ID, PlanID: &plan.ID}); err != nil {
		t.Fatal(err)
	}
	if err := q.AddMember(ctx, store.AddMemberParams{TeamID: tm.ID, UserID: aliceID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if err := q.AddMember(ctx, store.AddMemberParams{TeamID: tm.ID, UserID: bobID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.AddCredit(ctx, store.AddCreditParams{
		TeamID: tm.ID, At: time.Now(), Kind: "grant", Amount: 50000, ActorName: "system",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.AddCredit(ctx, store.AddCreditParams{
		TeamID: tm.ID, At: time.Now(), Kind: "usage", Amount: -5000, ActorName: "system",
	}); err != nil {
		t.Fatal(err)
	}

	// Warm planCache with the generous plan.
	if _, err := teams.cachedPlans(ctx, pool); err != nil {
		t.Fatal(err)
	}

	// Tighten plan directly in DB WITHOUT invalidating planCache (simulating a dropped Valkey bus notice).
	tightQuota, _ := json.Marshal(Quota{Workspaces: 1, CPUm: 8000, MemoryMB: 16384})
	tightPolicy, _ := json.Marshal(Policy{Allowances: []Allowance{}, Limits: []Limit{{Period: "day", Credits: 2}}})
	if _, err := pool.Exec(ctx, `UPDATE team_plans SET quota = $2, credit_policy = $3 WHERE id = $1`,
		plan.ID, tightQuota, tightPolicy); err != nil {
		t.Fatal(err)
	}

	// Admit must bypass stale planCache and enforce the fresh DB quota on tx.
	err = db.In(ctx, pool, func(tx *db.Tx) error {
		locked, err := teams.Lock(ctx, tx, tm.ID)
		if err != nil {
			return err
		}
		return teams.Admit(ctx, tx, locked, nil, false, Delta{Dimension: "workspaces", N: 2})
	})
	var aerr *apierr.Error
	if !errors.As(err, &aerr) || aerr.Code != "quota_exceeded.workspaces" {
		t.Fatalf("Admit with tightened DB quota = %v, want quota_exceeded.workspaces", err)
	}

	// Admit must also enforce the fresh DB credit spending limit on tx.
	err = db.In(ctx, pool, func(tx *db.Tx) error {
		locked, err := teams.Lock(ctx, tx, tm.ID)
		if err != nil {
			return err
		}
		return teams.Admit(ctx, tx, locked, nil, true, Delta{Dimension: "workspaces", N: 1})
	})
	if !errors.As(err, &aerr) || aerr.Code != "insufficient_credit" {
		t.Fatalf("Admit with tightened DB credit limit = %v, want insufficient_credit", err)
	}

	// 2. deleteAs re-checks Owner permission after acquiring t.Lock:
	// tx1 locks the team and demotes alice to member (uncommitted);
	// tx2's deleteAs passes pre-lock visible(..., Owner) and blocks on t.Lock;
	// tx1 commits, and tx2 must reject alice with 403 forbidden instead of deleting the team.
	tx1 := db.Begin(pool)
	defer tx1.Rollback(ctx)
	if _, err := teams.Lock(ctx, tx1, tm.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.New(tx1).SetMemberRole(ctx, store.SetMemberRoleParams{
		TeamID: tm.ID, UserID: aliceID, Role: "member",
	}); err != nil {
		t.Fatal(err)
	}

	delErrCh := make(chan error, 1)
	go func() {
		delErrCh <- db.In(ctx, pool, func(tx *db.Tx) error {
			return teams.deleteAs(ctx, tx, alice, tm.ID)
		})
	}()

	// Wait until tx2 is blocked waiting on tx1's row lock.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var waiting bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_locks WHERE NOT granted)`).Scan(&waiting); err == nil && waiting {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := tx1.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	delErr := <-delErrCh
	if !errors.As(delErr, &aerr) || aerr.Status != http.StatusForbidden {
		t.Fatalf("deleteAs after concurrent demotion = %v, want 403 forbidden", delErr)
	}
	still, err := q.GetTeam(ctx, tm.ID)
	if err != nil || still.Status != "active" {
		t.Fatalf("team status after rejected deleteAs = %q (err=%v), want active", still.Status, err)
	}
}
