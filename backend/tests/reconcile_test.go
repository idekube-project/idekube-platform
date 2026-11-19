package tests

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

func TestARowIsClaimedByOneReplicaAtATime(t *testing.T) {
	e := setup(t)
	e.workspace(e.alice(), e.template(), nil)
	r := e.reconciler("workspaces")
	claims := make([]int, 8)
	var wg sync.WaitGroup
	for i := range claims {
		wg.Go(func() {
			rows, err := r.Claim(e.ctx)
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
	claimed, err := r.Claim(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, len(claimed), 1)
	// The replica dies here: nothing is recorded, the lease simply runs out.
	n, _ := r.RunOnce(e.ctx)
	expect(t, n, 0)
	e.exec("UPDATE workspaces SET reconcile_at = now() - interval '1 second'")
	n, _ = r.RunOnce(e.ctx)
	expect(t, n, 1)
	expect(t, e.GET("/v1/workspaces/"+id, alice).get("phase").(string), "running")
}

func TestAChangeDuringReconciliationIsNotLost(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	r := e.reconciler("workspaces")
	claimed, err := r.Claim(e.ctx)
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

func TestADriverErrorIsSurfacedAndRetried(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	r := e.reconciler("workspaces")
	e.driver.set(nil, errors.New("cluster unreachable"))
	if _, err := r.RunOnce(e.ctx); err != nil {
		t.Fatal(err)
	}
	seen := e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("phase").(string), "starting")
	expect(t, seen.get("status_message").(string), "cluster unreachable")

	// A long message in Chinese is cut between characters, not inside one.
	e.driver.set(nil, errors.New(strings.Repeat("集群不可达", 200)))
	e.exec("UPDATE workspaces SET reconcile_at = now()")
	if _, err := r.RunOnce(e.ctx); err != nil {
		t.Fatal(err)
	}
	expect(t, utf8.RuneCountInString(e.GET("/v1/workspaces/"+id, alice).get("status_message").(string)), 500)

	e.driver.set(nil, nil)
	e.exec("UPDATE workspaces SET reconcile_at = now()")
	if _, err := r.RunOnce(e.ctx); err != nil {
		t.Fatal(err)
	}
	seen = e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("phase").(string), "running")
	expect(t, seen.get("status_message").(string), "")
}

func TestANudgeDuringReconciliationIsNotOverwritten(t *testing.T) {
	e := setup(t)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	r := e.reconciler("workspaces")
	claimed, err := r.Claim(e.ctx)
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
	late, err := r.Claim(e.ctx)
	if err != nil || len(late) != 1 {
		t.Fatal(late, err)
	}
	// The first replica stalls past its lease; another one claims and records.
	e.exec("UPDATE workspaces SET reconcile_at = now() - interval '1 second'")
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
	claimed, err := r.Claim(e.ctx)
	if err != nil || len(claimed) != 1 {
		t.Fatal(claimed, err)
	}
	// The worker is found silent while the attempt is under way, which leaves
	// the lease alone; the attempt then fails and must not undo that.
	e.exec("UPDATE workspaces SET phase = 'unreachable' WHERE id = '" + id + "'")
	e.driver.set(nil, errors.New("link closed"))
	if err := r.Process(e.ctx, claimed[0]); err != nil {
		t.Fatal(err)
	}
	seen := e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("phase").(string), "unreachable")
	expect(t, seen.get("status_message").(string), "link closed")
}
