package tests

import (
	"errors"
	"slices"
	"sync"
	"testing"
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

	e.driver.set(nil, nil)
	e.exec("UPDATE workspaces SET reconcile_at = now()")
	if _, err := r.RunOnce(e.ctx); err != nil {
		t.Fatal(err)
	}
	seen = e.GET("/v1/workspaces/"+id, alice)
	expect(t, seen.get("phase").(string), "running")
	expect(t, seen.get("status_message").(string), "")
}
