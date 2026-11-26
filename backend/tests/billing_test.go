package tests

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
)

func (e *env) billing(b team.Billing) {
	e.t.Helper()
	if b.PersonalPolicy.Allowances == nil {
		b.PersonalPolicy = team.Policy{Allowances: []team.Allowance{}, Limits: []team.Limit{}}
	}
	if b.Prices.Accelerators == nil {
		b.Prices.Accelerators = map[string]float64{}
	}
	if b.TeamPolicy.Allowances == nil {
		b.TeamPolicy = team.Policy{Allowances: []team.Allowance{}, Limits: []team.Limit{}}
	}
	e.configure("billing", b)
}

// meter charges every team as if an hour had passed since it was last metered.
func (e *env) meter() {
	e.t.Helper()
	e.exec("UPDATE teams SET metered_at = now() - interval '15 minutes'")
	e.run("team.meter")
}

func TestTeams_UsageChargedPerDayAndDimension(t *testing.T) {
	e := setup(t)
	e.billing(team.Billing{Prices: team.Prices{CPUCore: 4, MemoryGiB: 1, StorageGiB: 0.04}})
	alice := e.alice()
	personal := e.personal(alice)
	e.workspace(alice, e.template(), nil)
	e.reconcile()
	e.meter()
	e.meter()

	ledger := e.GET("/v1/teams/"+personal+"/ledger", alice)
	expect(t, num(ledger.get("total")), 1)
	entry := ledger.get("items", 0)
	expect(t, dig(entry, "kind").(string), "usage")
	// 15 minutes twice of 1 vCPU, 1 GiB of memory and 1 GiB of storage.
	expect(t, dig(entry, "detail", "cpu_m").(json.Number).String(), "2")
	expect(t, dig(entry, "detail", "memory_mb").(json.Number).String(), "0.5")
	expect(t, dig(entry, "detail", "storage_mb").(json.Number).String(), "0.02")
	expect(t, e.GET("/v1/teams/"+personal, alice).get("credit", "balance").(json.Number).String(), "-2.52")
}

// What a team's workspaces send and receive is charged by the GiB, at the
// rate their worker last measured; a sample gone stale counts no more.
func TestTeams_TrafficChargedByTheGiB(t *testing.T) {
	extended(t)
	e := setup(t)
	e.billing(team.Billing{Prices: team.Prices{NetworkGiB: 2}})
	alice := e.alice()
	personal := e.personal(alice)
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	// Half a MiB a second each way, for 15 minutes: 0.879 GiB at 2 credits a GiB.
	e.exec(`INSERT INTO observability_workspaces (workspace_id, worker_id, at, cpu_m, memory_mb, rx_bps, tx_bps)
		SELECT id, worker_id, now(), 0, 0, 524288, 524288 FROM workspaces WHERE id = $1`, id)
	e.meter()
	ledger := e.GET("/v1/teams/"+personal+"/ledger", alice)
	expect(t, dig(ledger.get("items", 0), "detail", "network_bps").(json.Number).String(), "1.758")
	e.exec(`UPDATE observability_workspaces SET at = now() - interval '1 hour'`)
	e.meter()
	ledger = e.GET("/v1/teams/"+personal+"/ledger", alice)
	expect(t, dig(ledger.get("items", 0), "detail", "network_bps").(json.Number).String(), "1.758")
}

func TestTeams_WithoutCreditCannotRunCompute(t *testing.T) {
	e := setup(t)
	e.billing(team.Billing{Enforce: true, Prices: team.Prices{CPUCore: 4}, InitialCredits: 1.5})
	root, alice, template := e.admin(), e.alice(), e.template()
	personal := e.personal(alice)
	id := e.workspace(alice, template, nil)["id"].(string)
	e.reconcile()

	// 1 vCPU for 15 minutes costs 1 credit; the second charge exhausts the balance.
	e.meter()
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("desired").(string), "running")
	e.meter()
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("desired").(string), "stopped")
	r := e.POST("/v1/workspaces/"+id+"/start", alice, nil)
	expect(t, r.status, http.StatusPaymentRequired, r.body)
	expect(t, r.get("code").(string), "insufficient_credit")
	// Storage is not compute: a volume can still be made.
	expect(t, e.POST("/v1/volumes", alice, map[string]any{"name": "data", "size_mb": 64}).status, http.StatusCreated)

	expect(t, e.POST("/v1/teams/"+personal+"/credits", alice, map[string]any{"credits": 10, "note": "x"}).status,
		http.StatusForbidden)
	granted := e.POST("/v1/teams/"+personal+"/credits", root, map[string]any{"credits": 10, "note": "top-up"})
	expect(t, granted.status, http.StatusOK, granted.body)
	expect(t, granted.get("credit", "balance").(json.Number).String(), "9.5")
	expect(t, e.POST("/v1/workspaces/"+id+"/start", alice, nil).status, http.StatusOK)
}

func TestTeams_AllowancesGrantedOncePerPeriodAndLimitsCapSpending(t *testing.T) {
	e := setup(t)
	policy := team.Policy{
		Allowances: []team.Allowance{{Period: "week", Credits: 5}},
		Limits:     []team.Limit{{Period: "day", Credits: 1}},
	}
	e.billing(team.Billing{Enforce: true, Prices: team.Prices{CPUCore: 4}, PersonalPolicy: policy})
	alice := e.alice()
	personal := e.personal(alice)
	e.run("team.allowances")
	e.run("team.allowances")
	detail := e.GET("/v1/teams/"+personal, alice)
	expect(t, detail.get("credit", "balance").(json.Number).String(), "5")
	expect(t, detail.get("credit", "limits", 0, "since").(string), time.Now().UTC().Format(time.DateOnly))

	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	e.meter()
	// The daily limit is spent although credit is left.
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("desired").(string), "stopped")
	r := e.POST("/v1/workspaces/"+id+"/start", alice, nil)
	expect(t, r.get("code").(string), "insufficient_credit")
	expect(t, e.GET("/v1/teams/"+personal, alice).get("credit", "balance").(json.Number).String(), "4")
}

func TestTeams_ComputeChargedOnlyOnceItRuns(t *testing.T) {
	e := setup(t)
	e.billing(team.Billing{Prices: team.Prices{CPUCore: 4}})
	alice := e.alice()
	personal := e.personal(alice)
	e.driver.set(&workerv1.Observation{Phase: workerv1.Phase_PHASE_PENDING, Message: "Unschedulable"}, nil)
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "starting")
	e.meter()
	expect(t, num(e.GET("/v1/teams/"+personal+"/ledger", alice).get("total")), 0)
	// It holds its quota all the same.
	expect(t, num(e.GET("/v1/teams/"+personal, alice).get("usage", "used", "cpu_m")), 1000)

	e.driver.set(nil, nil)
	e.exec("UPDATE workspaces SET reconcile_at = now()")
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "running")
	e.meter()
	entry := e.GET("/v1/teams/"+personal+"/ledger", alice).get("items", 0)
	expect(t, dig(entry, "detail", "cpu_m").(json.Number).String(), "1")
}

// A team's owners are told once each time its credit runs low, runs out,
// and when, out of credit past the grace its storage is given, its volumes
// are frozen: kept and charged, but neither made nor grown.
func TestTeams_ToldAsItsCreditRunsOut(t *testing.T) {
	extended(t)
	e := setup(t)
	e.billing(team.Billing{Enforce: true, Prices: team.Prices{CPUCore: 4}, InitialCredits: 3, WarnHours: 24, GraceDays: 14})
	root, alice := e.admin(), e.alice()
	personal := e.personal(alice)
	e.workspace(alice, e.template(), nil)
	e.reconcile()

	// 1 vCPU for 15 minutes costs 1 credit: 2 left last half an hour.
	e.meter()
	e.work()
	expect(t, len(e.kinds(alice)), 1, e.kinds(alice))
	expect(t, e.kinds(alice)[0], "team.credit_low")
	e.meter()
	e.work()
	expect(t, len(e.kinds(alice)), 1, e.kinds(alice))
	e.meter()
	e.work()
	expect(t, e.kinds(alice)[0], "team.credit_exhausted")
	expect(t, e.POST("/v1/volumes", alice, map[string]any{"name": "data", "size_mb": 64}).status, http.StatusCreated)

	// Past the grace, its volumes are frozen.
	e.exec("UPDATE teams SET exhausted_at = now() - interval '15 days' WHERE id = $1", personal)
	e.meter()
	e.work()
	expect(t, e.kinds(alice)[0], "team.credit_frozen")
	refused := e.POST("/v1/volumes", alice, map[string]any{"name": "more", "size_mb": 64})
	expect(t, refused.status, http.StatusPaymentRequired, refused.body)
	expect(t, refused.get("code").(string), "storage_frozen")

	// With credit again, they thaw.
	expect(t, e.POST("/v1/teams/"+personal+"/credits", root, map[string]any{"credits": 100, "note": "top-up"}).status, http.StatusOK)
	e.meter()
	expect(t, e.POST("/v1/volumes", alice, map[string]any{"name": "more", "size_mb": 64}).status, http.StatusCreated)
	// Low, out, the workspace stopped for it, and frozen.
	expect(t, len(e.kinds(alice)), 4, e.kinds(alice))
}

func TestTeams_PlansGiveTeamsQuotaAndCreditPolicy(t *testing.T) {
	e := setup(t)
	admin, alice := e.admin(), e.alice()
	personal := e.personal(alice)
	lab := e.POST("/v1/plans", admin, map[string]any{
		"name": "lab", "description": "For courses",
		"quota":         map[string]any{"workspaces": 20, "cpu_m": 16000, "memory_mb": 32768, "storage_mb": 102400},
		"credit_policy": map[string]any{"allowances": []any{map[string]any{"period": "week", "credits": 100}}, "limits": []any{}},
	})
	expect(t, lab.status, http.StatusCreated, lab.body)
	id := lab.get("id").(string)
	expect(t, e.POST("/v1/plans", admin, map[string]any{"name": "lab"}).status, http.StatusConflict)
	expect(t, e.POST("/v1/plans", alice, map[string]any{"name": "mine"}).status, http.StatusForbidden)

	// The default of shared teams, a team made now has it.
	made := e.PUT("/v1/plans/"+id, admin, map[string]any{"name": "lab", "quota": lab.get("quota"), "credit_policy": lab.get("credit_policy"), "default_for": "shared"})
	expect(t, made.status, http.StatusOK, made.body)
	shared := e.POST("/v1/teams", alice, map[string]any{"name": "course"})
	expect(t, shared.status, http.StatusCreated, shared.body)
	course := e.GET("/v1/teams/"+shared.get("id").(string), alice)
	expect(t, course.get("plan", "name"), any("lab"))
	expect(t, course.get("plan", "default"), any(true))
	expect(t, num(course.get("usage", "quota", "workspaces")), 20)
	expect(t, num(course.get("credit", "policy", "allowances", 0, "credits")), 100)
	// A personal team keeps the platform's.
	expect(t, e.GET("/v1/teams/"+personal, alice).get("plan"), nil)

	given := e.PUT("/v1/teams/"+personal+"/plan", admin, map[string]any{"plan_id": id})
	expect(t, given.status, http.StatusOK, given.body)
	expect(t, given.get("plan", "default"), any(false))
	expect(t, num(given.get("usage", "quota", "cpu_m")), 16000)
	expect(t, num(e.GET("/v1/plans", alice).get(0, "teams")), 1)
	expect(t, e.DELETE("/v1/plans/"+id, admin).status, http.StatusConflict)
	e.PUT("/v1/teams/"+personal+"/plan", admin, map[string]any{"plan_id": nil})
	// Changed, the plan changes what its teams have at once.
	changed := e.PUT("/v1/plans/"+id, admin, map[string]any{"name": "lab", "quota": map[string]any{"workspaces": 30}, "default_for": "shared"})
	expect(t, changed.status, http.StatusOK, changed.body)
	expect(t, num(e.GET("/v1/teams/"+shared.get("id").(string), alice).get("usage", "quota", "workspaces")), 30)
}

func TestTeams_AsksForMoreAndBillingAdministratorDecides(t *testing.T) {
	extended(t)
	e := setup(t)
	admin, alice := e.admin(), e.alice()
	personal := e.personal(alice)
	pro := e.POST("/v1/plans", admin, map[string]any{"name": "pro", "quota": map[string]any{"workspaces": 50}})
	created := e.POST("/v1/users", admin, map[string]any{"username": "bill", "password": "bill-password", "roles": []string{"billing_admin"}})
	expect(t, created.status, http.StatusCreated, created.body)
	bill := e.login("bill", "bill-password")

	asked := e.POST("/v1/teams/"+personal+"/requests", alice, map[string]any{"kind": "credits", "credits": 50, "reason": "a course starts"})
	expect(t, asked.status, http.StatusCreated, asked.body)
	again := e.POST("/v1/teams/"+personal+"/requests", alice, map[string]any{"kind": "credits", "credits": 5, "reason": "more"})
	expect(t, again.get("code"), any("request_pending"))
	waiting := e.GET("/v1/requests?status=pending", bill)
	expect(t, num(waiting.get("total")), 1)
	expect(t, waiting.get("items", 0, "team_id"), any(personal))
	e.work()
	expect(t, e.GET("/v1/notifications", bill).get("items", 0, "kind"), any("team.requested"))

	request := asked.get("id").(string)
	expect(t, e.POST("/v1/requests/"+request+"/approve", alice, map[string]any{}).status, http.StatusForbidden)
	approved := e.POST("/v1/requests/"+request+"/approve", bill, map[string]any{"note": "enjoy"})
	expect(t, approved.status, http.StatusOK, approved.body)
	expect(t, approved.get("status"), any("approved"))
	expect(t, e.GET("/v1/teams/"+personal, alice).get("credit", "balance").(json.Number).String(), "50")
	expect(t, e.POST("/v1/requests/"+request+"/reject", bill, map[string]any{}).get("code"), any("request_decided"))
	e.work()
	told := e.GET("/v1/notifications", alice).get("items", 0)
	expect(t, told.(map[string]any)["kind"], any("team.request_approved"))

	// Rejected, nothing changes; asked for a plan and approved, the team has it.
	quota := e.POST("/v1/teams/"+personal+"/requests", alice, map[string]any{"kind": "quota", "quota": map[string]any{"workspaces": 99}, "reason": "x"})
	e.POST("/v1/requests/"+quota.get("id").(string)+"/reject", bill, map[string]any{"note": "too much"})
	expect(t, num(e.GET("/v1/teams/"+personal, alice).get("usage", "quota", "workspaces")), 10)
	plan := e.POST("/v1/teams/"+personal+"/requests", alice, map[string]any{"kind": "plan", "plan_id": pro.get("id"), "reason": "y"})
	expect(t, plan.get("plan_name"), any("pro"))
	e.POST("/v1/requests/"+plan.get("id").(string)+"/approve", bill, map[string]any{})
	expect(t, e.GET("/v1/teams/"+personal, alice).get("plan", "name"), any("pro"))

	// The requester withdraws what still waits.
	last := e.POST("/v1/teams/"+personal+"/requests", alice, map[string]any{"kind": "credits", "credits": 1, "reason": "z"})
	expect(t, e.POST("/v1/requests/"+last.get("id").(string)+"/withdraw", alice, nil).get("status"), any("withdrawn"))
	expect(t, num(e.GET("/v1/teams/"+personal+"/requests", alice).get("total")), 4)
}

func TestTeams_MaxOwnedTeamsInPlansRequestsAndGracefulLowering(t *testing.T) {
	extended(t)
	e := setup(t)
	admin, alice := e.admin(), e.alice()
	personal := e.personal(alice)

	// Default comes from teams.max_owned_teams setting (3 -> lowered to 1).
	e.configure("teams", team.Settings{PersonalQuota: team.DefaultQuota(), TeamQuota: team.DefaultQuota(), MaxOwnedTeams: 1})
	expect(t, num(e.GET("/v1/meta", nil).get("team", "max_owned_teams")), 1)
	detail := e.GET("/v1/teams/"+personal, alice)
	expect(t, num(detail.get("team_limit", "owned")), 0)
	expect(t, num(detail.get("team_limit", "limit")), 1)
	expect(t, detail.get("team_limit", "source"), any("default"))

	// Create 1 team, then 2nd is blocked.
	first := e.POST("/v1/teams", alice, map[string]any{"name": "alpha"})
	expect(t, first.status, http.StatusCreated, first.body)
	expect(t, e.GET("/v1/teams/"+first.get("id").(string), alice).get("team_limit"), nil)
	blocked := e.POST("/v1/teams", alice, map[string]any{"name": "beta"})
	expect(t, blocked.status, http.StatusUnprocessableEntity, blocked.body)
	expect(t, blocked.get("code"), any("quota_exceeded.teams"))

	// A plan with max_owned_teams raises the limit for accounts on that plan.
	pro := e.POST("/v1/plans", admin, map[string]any{
		"name": "team-builder", "max_owned_teams": 3,
	})
	expect(t, pro.status, http.StatusCreated, pro.body)
	expect(t, num(pro.get("max_owned_teams")), 3)
	expect(t, e.PUT("/v1/teams/"+personal+"/plan", admin, map[string]any{"plan_id": pro.get("id")}).status, http.StatusOK)
	detail = e.GET("/v1/teams/"+personal, alice)
	expect(t, num(detail.get("team_limit", "limit")), 3)
	expect(t, detail.get("team_limit", "source"), any("plan"))

	expect(t, e.POST("/v1/teams", alice, map[string]any{"name": "beta"}).status, http.StatusCreated)
	expect(t, e.POST("/v1/teams", alice, map[string]any{"name": "gamma"}).status, http.StatusCreated)
	expect(t, e.POST("/v1/teams", alice, map[string]any{"name": "delta"}).get("code"), any("quota_exceeded.teams"))

	// Lowering the limit below owned (3 -> 1) keeps all 3 existing teams intact and only prevents creating a 4th.
	expect(t, e.PUT("/v1/plans/"+pro.get("id").(string), admin, map[string]any{
		"name": "team-builder", "max_owned_teams": 1,
	}).status, http.StatusOK)
	detail = e.GET("/v1/teams/"+personal, alice)
	expect(t, num(detail.get("team_limit", "owned")), 3)
	expect(t, num(detail.get("team_limit", "limit")), 1)
	expect(t, e.POST("/v1/teams", alice, map[string]any{"name": "delta"}).get("code"), any("quota_exceeded.teams"))
	// Existing shared teams are still listed and active.
	expect(t, num(e.GET("/v1/teams", alice).get("total")), 4)

	// User requests higher max_owned_teams via personal team's quota request; shared team cannot.
	expect(t, e.POST("/v1/teams/"+first.get("id").(string)+"/requests", alice, map[string]any{
		"kind": "quota", "max_owned_teams": 5, "reason": "wrong team",
	}).status, http.StatusUnprocessableEntity)
	req := e.POST("/v1/teams/"+personal+"/requests", alice, map[string]any{
		"kind": "quota", "max_owned_teams": 4, "reason": "need a fourth team",
	})
	expect(t, req.status, http.StatusCreated, req.body)
	expect(t, num(req.get("max_owned_teams")), 4)
	expect(t, e.POST("/v1/requests/"+req.get("id").(string)+"/approve", admin, map[string]any{"note": "ok"}).status, http.StatusOK)

	detail = e.GET("/v1/teams/"+personal, alice)
	expect(t, num(detail.get("team_limit", "limit")), 4)
	expect(t, detail.get("team_limit", "source"), any("custom"))
	expect(t, num(detail.get("team_limit", "custom")), 4)
	expect(t, e.POST("/v1/teams", alice, map[string]any{"name": "delta"}).status, http.StatusCreated)
	expect(t, e.POST("/v1/teams", alice, map[string]any{"name": "epsilon"}).get("code"), any("quota_exceeded.teams"))

	// Admin can clear custom override back to plan/default via PATCH.
	cleared := e.PATCH("/v1/teams/"+personal, admin, map[string]any{"max_owned_teams": nil})
	expect(t, cleared.status, http.StatusOK, cleared.body)
	expect(t, cleared.get("team_limit", "custom"), nil)
	expect(t, cleared.get("team_limit", "source"), any("plan"))
	expect(t, num(cleared.get("team_limit", "limit")), 1)
}

func TestTeams_CreditExpiryFEFOAndRequestApproval(t *testing.T) {
	e := setup(t)
	e.billing(team.Billing{Enforce: true, Prices: team.Prices{CPUCore: 4}})
	root, alice := e.admin(), e.alice()
	personal := e.personal(alice)

	// Negative clawback rejects expiration.
	badClawback := e.POST("/v1/teams/"+personal+"/credits", root, map[string]any{
		"credits": -5, "note": "bad", "expires_in": "7d",
	})
	expect(t, badClawback.status, http.StatusUnprocessableEntity, badClawback.body)

	// Grant permanent (+5), 7d (+2), and custom exact expires_at (+3) credits.
	expect(t, e.POST("/v1/teams/"+personal+"/credits", root, map[string]any{
		"credits": 5, "note": "perm",
	}).status, http.StatusOK)
	g7 := e.POST("/v1/teams/"+personal+"/credits", root, map[string]any{
		"credits": 2, "note": "week", "expires_in": "7d",
	})
	expect(t, g7.status, http.StatusOK, g7.body)
	customExp := time.Now().UTC().AddDate(0, 1, 0).Truncate(time.Second)
	g1m := e.POST("/v1/teams/"+personal+"/credits", root, map[string]any{
		"credits": 3, "note": "month", "expires_at": customExp.Format(time.RFC3339),
	})
	expect(t, g1m.status, http.StatusOK, g1m.body)
	expect(t, g1m.get("credit", "balance").(json.Number).String(), "10")
	expect(t, g1m.get("credit", "expiring_credits").(json.Number).String(), "5")
	firstExpiry := g1m.get("credit", "next_expires_at").(string)

	// Meter 1 credit of CPU usage: consumes from the 7d lot first (FEFO).
	e.workspace(alice, e.template(), nil)
	e.reconcile()
	e.meter()

	detail := e.GET("/v1/teams/"+personal, alice)
	expect(t, detail.get("credit", "balance").(json.Number).String(), "9")
	expect(t, detail.get("credit", "expiring_credits").(json.Number).String(), "4")
	expect(t, detail.get("credit", "next_expires_at").(string), firstExpiry)

	// Negative clawback of 2 consumes remaining 1 from 7d and 1 from 1m; next_expires_at advances to 1m lot.
	claw := e.POST("/v1/teams/"+personal+"/credits", root, map[string]any{
		"credits": -2, "note": "adjust",
	})
	expect(t, claw.status, http.StatusOK, claw.body)
	expect(t, claw.get("credit", "balance").(json.Number).String(), "7")
	expect(t, claw.get("credit", "expiring_credits").(json.Number).String(), "2")
	secondExpiry := claw.get("credit", "next_expires_at").(string)
	if secondExpiry == firstExpiry {
		t.Fatalf("expected next_expires_at to advance past exhausted 7d lot (%s)", firstExpiry)
	}

	// Expire the 1m lot and run team.expire_credits twice (idempotent).
	e.exec(`UPDATE credit_ledger SET expires_at = now() - interval '1 minute' WHERE team_id = $1 AND note = 'month'`, personal)
	e.run("team.expire_credits")
	e.run("team.expire_credits")

	afterExpire := e.GET("/v1/teams/"+personal, alice)
	expect(t, afterExpire.get("credit", "balance").(json.Number).String(), "5")
	expect(t, afterExpire.get("credit", "expiring_credits").(json.Number).String(), "0")
	expect(t, afterExpire.get("credit", "next_expires_at"), nil)

	ledger := e.GET("/v1/teams/"+personal+"/ledger", alice)
	expireRows := 0
	for i := range int(num(ledger.get("total"))) {
		entry := ledger.get("items", i)
		if dig(entry, "kind").(string) == "expire" {
			expireRows++
			expect(t, dig(entry, "credits").(json.Number).String(), "-2")
		}
	}
	expect(t, expireRows, 1)

	// Credit request has no requester-chosen expiry; only the approver sets expiration.
	asked := e.POST("/v1/teams/"+personal+"/requests", alice, map[string]any{
		"kind": "credits", "credits": 10, "reason": "sprint",
	})
	expect(t, asked.status, http.StatusCreated, asked.body)
	expect(t, asked.get("expires_at"), nil)

	approved := e.POST("/v1/requests/"+asked.get("id").(string)+"/approve", root, map[string]any{
		"note": "granted for 14 days", "expires_in": "14d",
	})
	expect(t, approved.status, http.StatusOK, approved.body)
	reqExpiry := approved.get("expires_at").(string)

	final := e.GET("/v1/teams/"+personal, alice)
	expect(t, final.get("credit", "balance").(json.Number).String(), "15")
	expect(t, final.get("credit", "expiring_credits").(json.Number).String(), "10")
	expect(t, final.get("credit", "next_expires_at").(string), reqExpiry)
}

func TestTeams_BillingV2PermissionsQuotaOverridesAndSchedules(t *testing.T) {
	extended(t)
	e := setup(t)
	admin, alice := e.admin(), e.alice()
	personal := e.personal(alice)

	// Custom role with ONLY billing:quota (no team:manage, no team:read).
	expect(t, e.POST("/v1/roles", admin, map[string]any{
		"name":        "quota_ops",
		"permissions": []string{"billing:quota"},
	}).status, http.StatusCreated)
	expect(t, e.POST("/v1/users", admin, map[string]any{
		"username": "qops", "password": "qops-password", "roles": []string{"quota_ops"},
	}).status, http.StatusCreated)
	qops := e.login("qops", "qops-password")

	// quota_ops can read all teams, read team details, edit quota/policy/max_owned_teams,
	// and set/revoke temporary quota overrides, but CANNOT rename/delete teams or grant credits.
	expect(t, e.GET("/v1/teams?all=true", qops).status, http.StatusOK)
	expect(t, e.GET("/v1/teams/"+personal, qops).status, http.StatusOK)
	expect(t, e.PATCH("/v1/teams/"+personal, qops, map[string]any{"name": "hijacked"}).status, http.StatusForbidden)
	expect(t, e.POST("/v1/teams/"+personal+"/credits", qops, map[string]any{"credits": 5, "note": "no"}).status, http.StatusForbidden)

	// A scoped API token with only billing:quota cannot create/delete teams or
	// rename even its own team, while still allowed to update quota and overrides.
	e.confirm(qops, "qops-password")
	tokRes := e.POST("/v1/users/me/tokens", qops, map[string]any{
		"name":   "quota-only",
		"scopes": []string{"billing:quota"},
	})
	expect(t, tokRes.status, http.StatusCreated, tokRes.body)
	quotaToken := headers{"Authorization": "Bearer " + tokRes.get("token").(string)}
	qopsPersonal := e.personal(qops)
	expect(t, e.POST("/v1/teams", quotaToken, map[string]any{"name": "nope"}).status, http.StatusForbidden)
	expect(t, e.DELETE("/v1/teams/"+personal, quotaToken).status, http.StatusForbidden)
	renameOwn := e.PATCH("/v1/teams/"+qopsPersonal, quotaToken, map[string]any{"name": "hijacked"})
	expect(t, renameOwn.status, http.StatusForbidden, renameOwn.body)
	expect(t, renameOwn.get("code"), any("insufficient_scope"))
	expect(t, e.PATCH("/v1/teams/"+personal, quotaToken, map[string]any{"quota": map[string]any{"workspaces": 7}}).status, http.StatusOK)

	patched := e.PATCH("/v1/teams/"+personal, qops, map[string]any{
		"quota":           map[string]any{"workspaces": 6},
		"max_owned_teams": 2,
	})
	expect(t, patched.status, http.StatusOK, patched.body)
	expect(t, num(patched.get("usage", "quota", "workspaces")), 6)
	expect(t, patched.get("quota_source"), any("custom"))

	// Set a temporary quota override preserving the baseline (6 workspaces).
	ov := e.PUT("/v1/teams/"+personal+"/quota-override", qops, map[string]any{
		"quota":           map[string]any{"workspaces": 15},
		"max_owned_teams": 5,
		"expires_in":      "7d",
		"note":            "temporary boost",
	})
	expect(t, ov.status, http.StatusOK, ov.body)
	expect(t, num(ov.get("usage", "quota", "workspaces")), 15)
	expect(t, num(ov.get("baseline_quota", "workspaces")), 6)
	expect(t, ov.get("quota_source"), any("override"))
	expect(t, ov.get("team_limit", "source"), any("override"))
	expect(t, num(ov.get("team_limit", "limit")), 5)

	// Revoking reverts immediately to baseline.
	revoked := e.DELETE("/v1/teams/"+personal+"/quota-override", qops)
	expect(t, revoked.status, http.StatusOK, revoked.body)
	expect(t, num(revoked.get("usage", "quota", "workspaces")), 6)
	expect(t, revoked.get("quota_override"), nil)
	expect(t, revoked.get("quota_source"), any("custom"))

	// Approving a quota request temporarily creates an override without clobbering baseline.
	qreq := e.POST("/v1/teams/"+personal+"/requests", alice, map[string]any{
		"kind": "quota", "quota": map[string]any{"workspaces": 20}, "reason": "workshop",
	})
	expect(t, qreq.status, http.StatusCreated, qreq.body)
	qapp := e.POST("/v1/requests/"+qreq.get("id").(string)+"/approve", admin, map[string]any{
		"note": "7d workshop boost", "expires_in": "7d",
	})
	expect(t, qapp.status, http.StatusOK, qapp.body)
	if qapp.get("expires_at") == nil {
		t.Fatalf("expected expires_at on temporary quota approval: %s", qapp.body)
	}
	afterTemp := e.GET("/v1/teams/"+personal, alice)
	expect(t, num(afterTemp.get("usage", "quota", "workspaces")), 20)
	expect(t, num(afterTemp.get("baseline_quota", "workspaces")), 6)

	// Expire the temporary override via job -> reverts to baseline and notifies owner.
	e.exec(`UPDATE team_quota_overrides SET starts_at = now() - interval '2 minutes', expires_at = now() - interval '1 minute' WHERE team_id = $1 AND status = 'active'`, personal)
	e.run("team.expire_quota_overrides")
	e.work()
	reverted := e.GET("/v1/teams/"+personal, alice)
	expect(t, num(reverted.get("usage", "quota", "workspaces")), 6)
	expect(t, reverted.get("quota_override"), nil)
	expect(t, e.GET("/v1/notifications", alice).get("items", 0, "kind"), any("team.quota_override_expired"))

	// Cron credit schedules: preview, create, dispatch, execute, delete.
	prev := e.GET("/v1/billing/schedules/preview?cron=0+9+1+*+*&timezone=Asia/Shanghai&count=3", admin)
	expect(t, prev.status, http.StatusOK, prev.body)
	expect(t, len(prev.get("next_runs").([]any)), 3)

	expect(t, e.POST("/v1/billing/schedules", admin, map[string]any{
		"name": "   ", "target_kind": "all_teams", "cron_expr": "0 0 * * *", "timezone": "UTC", "credits": 5,
	}).status, http.StatusUnprocessableEntity)

	created := e.POST("/v1/billing/schedules", admin, map[string]any{
		"name":           "personal-boost",
		"target_kind":    "team",
		"target_team_id": personal,
		"cron_expr":      "0 0 * * *",
		"timezone":       "UTC",
		"credits":        12.5,
		"validity_spec":  "30d",
		"note":           "daily scheduled grant",
	})
	expect(t, created.status, http.StatusCreated, created.body)
	schedID := created.get("id").(string)
	expect(t, e.GET("/v1/billing/schedules", qops).status, http.StatusForbidden)
	expect(t, e.GET("/v1/billing/schedules", admin).status, http.StatusOK)

	e.exec(`UPDATE credit_schedules SET next_run_at = now() - interval '1 minute' WHERE id = $1`, schedID)
	e.run("team.credit_schedules")
	e.work()

	afterSched := e.GET("/v1/teams/"+personal, alice)
	expect(t, afterSched.get("credit", "balance").(json.Number).String(), "12.5")
	expect(t, afterSched.get("credit", "expiring_credits").(json.Number).String(), "12.5")
	expect(t, e.DELETE("/v1/billing/schedules/"+schedID, admin).status, http.StatusNoContent)
}
