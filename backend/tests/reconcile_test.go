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

func TestARowIsClaimedByOneReplicaAtATime(t *testing.T) {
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

func TestACrashedReplicaLosesItsClaim(t *testing.T) {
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
	n, _ := r.RunOnce(e.ctx)
	expect(t, n, 0)
	e.exec("UPDATE workspaces SET lease_until = now() - interval '1 second'")
	n, _ = r.RunOnce(e.ctx)
	expect(t, n, 1)
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "running")
}

func TestAChangeDuringReconciliationIsNotLost(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	r := e.reconciler("workspaces")
	claimed, err := r.Claim(e.ctx, reconcile.Batch)
	if err != nil || len(claimed) != 1 {
		t.Fatal(claimed, err)
	}
	// The user stops the workspace while a replica is still applying the old spec.
	e.POST("/v1/workspaces/"+id+"/stop", alice, nil)
	if err := r.Process(e.ctx, claimed[0]); err != nil {
		t.Fatal(err)
	}
	seen := e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("desired").(string), "stopped")
	expect(t, seen.get("phase").(string), "stopping")
	n, _ := r.RunOnce(e.ctx)
	expect(t, n, 1)
	expect(t, e.driver.workspace(id).Running, false)
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "stopped")
}

// A failure keeps the phase, tells why in words that may be shown, and
// tries again later, ever later while it goes on failing.
func TestAFailureIsToldAndTriedAgainLater(t *testing.T) {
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
	n, err := r.RunOnce(e.ctx)
	expect(t, n, 1, err)
	seen := e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("phase").(string), "starting")
	expect(t, seen.get("status_code").(string), "worker_unreachable")
	first := wait()

	// What went wrong inside is logged, not shown.
	e.driver.set(nil, errors.New("pq: relation \"secrets\" does not exist"))
	_, _ = r.RunOnce(e.ctx)
	seen = e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("status_code").(string), "internal_error")
	if strings.Contains(seen.get("status_message").(string), "secrets") {
		t.Fatal("an internal error was shown:", seen.get("status_message"))
	}
	if second := wait(); second <= first {
		t.Fatal("the backoff did not grow:", first, second)
	}

	e.driver.set(nil, nil)
	_, _ = r.RunOnce(e.ctx)
	seen = e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("phase").(string), "running")
	expect(t, seen.get("status_code").(string), "")
	expect(t, seen.get("status_message").(string), "")
}

// A failure that trying again cannot fix parks the row, which is looked at
// again once it changes.
func TestAPermanentFailureWaitsForAChange(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	r := e.reconciler("workspaces")
	e.driver.set(nil, worker.ErrOutdated)
	n, err := r.RunOnce(e.ctx)
	expect(t, n, 1, err)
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
func TestAnObservationIsToldInWholeCharacters(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.driver.set(&workerv1.Observation{Phase: workerv1.Phase_PHASE_FAILED, Message: strings.Repeat("镜像拉取失败", 200)}, nil)
	_, err := e.reconciler("workspaces").RunOnce(e.ctx)
	expect(t, err, nil)
	expect(t, utf8.RuneCountInString(e.GET("/v1/workspaces/"+id, alice).get("status_message").(string)), 500)
}

// A change made while a replica acts lets the replica's lease alone: the
// row is due again and is taken up once the replica has let it go, never by
// two at once.
func TestAChangeDuringReconciliationLeavesTheLeaseAlone(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	r := e.reconciler("workspaces")
	claimed, err := r.Claim(e.ctx, reconcile.Batch)
	if err != nil || len(claimed) != 1 {
		t.Fatal(claimed, err)
	}
	e.POST("/v1/workspaces/"+id+"/stop", alice, nil)
	again, err := r.Claim(e.ctx, reconcile.Batch)
	expect(t, len(again), 0, err)
	expect(t, r.Process(e.ctx, claimed[0]), nil)
	n, _ := r.RunOnce(e.ctx)
	expect(t, n, 1)
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "stopped")
}

func TestANudgeDuringReconciliationIsNotOverwritten(t *testing.T) {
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
	n, _ := r.RunOnce(e.ctx)
	expect(t, n, 1)
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "running")
}

func TestAReplicaWhoseLeaseRanOutRecordsNothing(t *testing.T) {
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
	n, _ := r.RunOnce(e.ctx)
	expect(t, n, 1)
	e.driver.set(nil, nil)
	if err := r.Process(e.ctx, late[0]); err != nil {
		t.Fatal(err)
	}
	seen := e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("phase").(string), "failed")
	expect(t, seen.get("status_message").(string), "image not found")
}

func TestAFailedAttemptKeepsWhatWasRecordedMeanwhile(t *testing.T) {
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
	e.exec("UPDATE workspaces SET phase = 'unreachable' WHERE id = '" + id + "'")
	e.driver.set(nil, link.ErrClosed)
	if err := r.Process(e.ctx, claimed[0]); err != nil {
		t.Fatal(err)
	}
	seen := e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("phase").(string), "unreachable")
	expect(t, seen.get("status_code").(string), "worker_unreachable")
}
