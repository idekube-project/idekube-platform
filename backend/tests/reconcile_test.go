package tests

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/idekube-project/idekube-platform/backend/core/reconcile"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
)

// runOnce reconciles the rows due once, with r, and says how many it took.
func (e *env) runOnce(r *reconcile.Reconciler) int {
	e.t.Helper()
	n, err := r.RunOnce(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestWorkers_RowClaimedByOneReplicaAtATime(t *testing.T) {
	e := setup(t)
	e.workspace(e.alice(), e.template(), nil)
	r := e.reconciler("workspaces")
	claims := make([]int, 8)
	var wg sync.WaitGroup
	for i := range claims {
		wg.Go(func() {
			rows, err := r.Claim(e.ctx, reconcile.Batch)
			if err != nil {
				t.Error(err)
			}
			claims[i] = len(rows)
		})
	}
	wg.Wait()
	slices.Sort(claims)
	expect(t, slices.Equal(claims, []int{0, 0, 0, 0, 0, 0, 0, 1}), true, claims)
}

func TestWorkers_CrashedReplicaLosesClaim(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	r := e.reconciler("workspaces")
	claimed, err := r.Claim(e.ctx, reconcile.Batch)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, len(claimed), 1)
	// The replica dies here: nothing is recorded, the lease simply runs out.
	expect(t, e.runOnce(r), 0)
	e.exec("UPDATE workspaces SET lease_until = now() - interval '1 second'")
	expect(t, e.runOnce(r), 1)
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "running")
}

// A change made while a replica acts is not lost, and lets the replica's
// lease alone: the row is due again and is taken up once the replica has let
// it go, never by two at once.
func TestWorkers_ChangeDuringReconciliationNotLost(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	r := e.reconciler("workspaces")
	claimed, err := r.Claim(e.ctx, reconcile.Batch)
	if err != nil || len(claimed) != 1 {
		t.Fatal(claimed, err)
	}
	// The user stops the workspace while a replica is still applying the old spec.
	expect(t, e.POST("/v1/workspaces/"+id+"/stop", alice, nil).status, http.StatusOK)
	again, err := r.Claim(e.ctx, reconcile.Batch)
	expect(t, len(again), 0, err)
	if err := r.Process(e.ctx, claimed[0]); err != nil {
		t.Fatal(err)
	}
	seen := e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("desired").(string), "stopped")
	expect(t, seen.get("phase").(string), "stopping")
	expect(t, e.runOnce(r), 1)
	expect(t, e.driver.workspace(id).Running, false)
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "stopped")
}

// A failure keeps the phase, tells why in words that may be shown, and
// tries again later, ever later while it goes on failing.
func TestWorkers_FailureToldAndTriedAgainLater(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	r := e.reconciler("workspaces")
	wait := func() time.Duration {
		var d time.Duration
		e.scan(&d, "SELECT reconcile_at - now() FROM workspaces WHERE id = $1", id)
		e.exec("UPDATE workspaces SET reconcile_at = now() WHERE id = $1", id)
		return d
	}
	e.driver.set(nil, link.ErrClosed)
	expect(t, e.runOnce(r), 1)
	seen := e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("phase").(string), "starting")
	expect(t, seen.get("status_code").(string), "worker_unreachable")
	first := wait()

	// What went wrong inside is logged, not shown.
	e.driver.set(nil, errors.New("pq: relation \"secrets\" does not exist"))
	e.runOnce(r)
	seen = e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("status_code").(string), "internal_error")
	if strings.Contains(seen.get("status_message").(string), "secrets") {
		t.Fatal("an internal error was shown:", seen.get("status_message"))
	}
	if second := wait(); second <= first {
		t.Fatal("the backoff did not grow:", first, second)
	}

	e.driver.set(nil, nil)
	e.runOnce(r)
	seen = e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("phase").(string), "running")
	expect(t, seen.get("status_code").(string), "")
	expect(t, seen.get("status_message").(string), "")
}

// A failure that trying again cannot fix parks the row, which is looked at
// again once it changes.
func TestWorkers_PermanentFailureWaitsForChange(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	r := e.reconciler("workspaces")
	e.driver.set(nil, worker.ErrOutdated)
	expect(t, e.runOnce(r), 1)
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("status_code").(string), "worker_outdated")
	var parked bool
	e.scan(&parked, "SELECT reconcile_at IS NULL FROM workspaces WHERE id = $1", id)
	if !parked {
		t.Fatal("a permanent failure is tried again on a timer")
	}

	e.driver.set(nil, nil)
	expect(t, e.POST("/v1/workspaces/"+id+"/stop", alice, nil).status, http.StatusOK)
	e.reconcile()
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "stopped")
}

// What the worker observed is shown; a long message in Chinese is cut
// between characters, not inside one.
func TestWorkers_ObservationToldInWholeCharacters(t *testing.T) {
	extended(t)
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.driver.set(&workerv1.Observation{Phase: workerv1.Phase_PHASE_FAILED, Message: strings.Repeat("镜像拉取失败", 200)}, nil)
	e.runOnce(e.reconciler("workspaces"))
	expect(t, utf8.RuneCountInString(e.GET("/v1/workspaces/"+id, alice).get("status_message").(string)), 500)
}

func TestWorkers_NudgeDuringReconciliationNotOverwritten(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	r := e.reconciler("workspaces")
	claimed, err := r.Claim(e.ctx, reconcile.Batch)
	if err != nil || len(claimed) != 1 {
		t.Fatal(claimed, err)
	}
	// The cluster reports a change while the replica is still acting: the row
	// must stay due rather than take the requeue of an outcome that predates it.
	e.exec("UPDATE workspaces SET reconcile_at = now()")
	if err := r.Process(e.ctx, claimed[0]); err != nil {
		t.Fatal(err)
	}
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "starting")
	expect(t, e.runOnce(r), 1)
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "running")
}

func TestWorkers_ReplicaWhoseLeaseRanOutRecordsNothing(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	r := e.reconciler("workspaces")
	late, err := r.Claim(e.ctx, reconcile.Batch)
	if err != nil || len(late) != 1 {
		t.Fatal(late, err)
	}
	// The first replica stalls past its lease; another one claims and records.
	e.exec("UPDATE workspaces SET lease_until = now() - interval '1 second'")
	e.driver.set(&workerv1.Observation{Phase: workerv1.Phase_PHASE_FAILED, Message: "image not found"}, nil)
	expect(t, e.runOnce(r), 1)
	e.driver.set(nil, nil)
	if err := r.Process(e.ctx, late[0]); err != nil {
		t.Fatal(err)
	}
	seen := e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("phase").(string), "failed")
	expect(t, seen.get("status_message").(string), "image not found")
}

func TestWorkers_FailedAttemptKeepsWhatWasRecordedMeanwhile(t *testing.T) {
	extended(t)
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	r := e.reconciler("workspaces")
	claimed, err := r.Claim(e.ctx, reconcile.Batch)
	if err != nil || len(claimed) != 1 {
		t.Fatal(claimed, err)
	}
	// The worker is found silent while the attempt is under way, which leaves
	// the lease alone; the attempt then fails and must not undo that.
	e.exec("UPDATE workspaces SET phase = 'unreachable' WHERE id = $1", id)
	e.driver.set(nil, link.ErrClosed)
	if err := r.Process(e.ctx, claimed[0]); err != nil {
		t.Fatal(err)
	}
	seen := e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("phase").(string), "unreachable")
	expect(t, seen.get("status_code").(string), "worker_unreachable")
}

// A renewal snapshotted before Record clears lease_until must never re-stamp
// a 60s zombie lease onto a row whose claims counter did not change.
func TestWorkers_StaleRenewDoesNotResurrectClearedLease(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	r := e.reconciler("workspaces")

	// 1. Pending observation: Record clears lease_until and schedules a 15s requeue.
	e.driver.set(&workerv1.Observation{Phase: workerv1.Phase_PHASE_PENDING}, nil)
	claimed, err := r.Claim(e.ctx, reconcile.Batch)
	if err != nil || len(claimed) != 1 {
		t.Fatal(claimed, err)
	}
	if err := r.Process(e.ctx, claimed[0]); err != nil {
		t.Fatal(err)
	}
	kept, err := r.Renew(e.ctx, claimed)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, len(kept), 0)
	var leaseCleared bool
	e.scan(&leaseCleared, "SELECT lease_until IS NULL FROM workspaces WHERE id = $1", id)
	expect(t, leaseCleared, true)

	// An immediate cluster nudge must make the row claimable right away, not wait for Lease.
	e.exec("UPDATE workspaces SET reconcile_at = now() WHERE id = $1", id)
	e.driver.set(nil, nil)
	claimed2, err := r.Claim(e.ctx, reconcile.Batch)
	if err != nil || len(claimed2) != 1 {
		t.Fatalf("expected immediate claim after nudge, got %v (err=%v)", claimed2, err)
	}

	// 2. Nudged during reconciliation (case due): Record clears lease_until and keeps reconcile_at.
	e.exec("UPDATE workspaces SET reconcile_at = now() WHERE id = $1", id)
	if err := r.Process(e.ctx, claimed2[0]); err != nil {
		t.Fatal(err)
	}
	kept, err = r.Renew(e.ctx, claimed2)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, len(kept), 0)
	e.scan(&leaseCleared, "SELECT lease_until IS NULL FROM workspaces WHERE id = $1", id)
	expect(t, leaseCleared, true)

	// The row stays immediately claimable and converges to running.
	claimed3, err := r.Claim(e.ctx, reconcile.Batch)
	if err != nil || len(claimed3) != 1 {
		t.Fatalf("expected immediate claim after due Record, got %v (err=%v)", claimed3, err)
	}
	if err := r.Process(e.ctx, claimed3[0]); err != nil {
		t.Fatal(err)
	}
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "running")

	// 3. Parked running row: stale Renew/Release must leave both lease_until and reconcile_at NULL.
	kept, err = r.Renew(e.ctx, claimed3)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, len(kept), 0)
	if err := r.Release(e.ctx, claimed3); err != nil {
		t.Fatal(err)
	}
	var parked bool
	e.scan(&parked, "SELECT lease_until IS NULL AND reconcile_at IS NULL FROM workspaces WHERE id = $1", id)
	expect(t, parked, true)
}

func TestWorkers_ResizeHasASeparateStartupDeadline(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	path := "/v1/workspaces/" + id
	e.reconcile()
	e.exec("UPDATE workspaces SET started_at = now() - interval '1 day', starting_at = now() - interval '1 day' WHERE id = $1", id)
	before := e.GET(path, alice).get("started_at")
	res := e.PATCH(path, alice, map[string]any{"cpu_m": 500})
	expect(t, res.status, http.StatusOK, res.body)
	e.run("workspace.give_up_starting")
	got := e.GET(path, alice)
	expect(t, got.get("phase"), any("starting"))
	expect(t, got.get("started_at"), before)
	e.exec("UPDATE workspaces SET starting_at = now() - interval '1 hour' WHERE id = $1", id)
	e.run("workspace.give_up_starting")
	expect(t, e.GET(path, alice).get("desired"), any("stopped"))
}

func TestWorkers_StartupDiagnosticIsRestrictedAndTracksTheCurrentAttempt(t *testing.T) {
	e := setup(t)
	alice, root := e.alice(), e.admin()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	path := "/v1/workspaces/" + id
	r := e.reconciler("workspaces")
	e.driver.set(&workerv1.Observation{Phase: workerv1.Phase_PHASE_FAILED, Message: "failed to start", StartupDiagnostic: "workspace CrashLoopBackOff exit=1"}, nil)
	expect(t, e.runOnce(r), 1)
	expect(t, e.GET(path, root).get("startup_diagnostic"), any("workspace CrashLoopBackOff exit=1"))
	expect(t, e.GET(path, alice).get("startup_diagnostic"), any(nil))
	expect(t, e.GET(path, e.user("bob")).status, http.StatusNotFound)
	expect(t, e.GET("/v1/workspaces?all=true", root).get("items", 0, "startup_diagnostic"), any(nil))
	e.confirm(root, "admin-password")
	ro := e.POST("/v1/users/me/tokens", root, map[string]any{"name": "reader", "scopes": []string{"workspace:read"}})
	expect(t, ro.status, http.StatusCreated, ro.body)
	read := e.GET(path, headers{"Authorization": "Bearer " + ro.get("token").(string)})
	expect(t, read.status, http.StatusOK)
	expect(t, read.get("startup_diagnostic"), any(nil))
	expect(t, num(read.get("mount_count")), 1)
	expect(t, e.GET("/v1/volumes?workspace_id="+id+"&all=true", headers{"Authorization": "Bearer " + ro.get("token").(string)}).status, http.StatusForbidden)

	e.driver.set(&workerv1.Observation{Phase: workerv1.Phase_PHASE_PENDING, StartupDiagnostic: strings.Repeat("界", 501)}, nil)
	e.exec("UPDATE workspaces SET reconcile_at = now() WHERE id = $1", id)
	expect(t, e.runOnce(r), 1)
	want := strings.Repeat("界", 500)
	expect(t, e.GET(path, root).get("startup_diagnostic"), any(want))
	for _, phase := range []workerv1.Phase{workerv1.Phase_PHASE_FAILED, workerv1.Phase_PHASE_PENDING} {
		e.driver.set(&workerv1.Observation{Phase: phase}, nil)
		e.exec("UPDATE workspaces SET reconcile_at = now() WHERE id = $1", id)
		expect(t, e.runOnce(r), 1)
		expect(t, e.GET(path, root).get("startup_diagnostic"), any(want))
	}
	e.exec("UPDATE workspaces SET starting_at = now() - interval '1 hour' WHERE id = $1", id)
	e.run("workspace.give_up_starting")
	e.driver.set(nil, nil)
	expect(t, e.runOnce(r), 1)
	stopped := e.GET(path, root)
	expect(t, stopped.get("phase"), any("stopped"))
	expect(t, stopped.get("startup_diagnostic"), any(want))
	expect(t, e.POST(path+"/start", alice, nil).status, http.StatusOK)
	expect(t, e.GET(path, root).get("startup_diagnostic"), any(nil))
	expect(t, e.runOnce(r), 1)
	expect(t, e.GET(path, root).get("phase"), any("running"))
}
