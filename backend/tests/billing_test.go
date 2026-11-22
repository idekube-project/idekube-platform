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

func TestUsageIsChargedPerDayAndDimension(t *testing.T) {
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

func TestATeamWithoutCreditCannotRunCompute(t *testing.T) {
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

func TestAllowancesAreGrantedOncePerPeriodAndLimitsCapSpending(t *testing.T) {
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

func TestComputeIsChargedOnlyOnceItRuns(t *testing.T) {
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
func TestATeamIsToldAsItsCreditRunsOut(t *testing.T) {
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
