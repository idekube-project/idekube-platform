//go:build load

// The load tests drive many resources through real agents on real links,
// against a real database. They are not run by default:
//
//	go test -tags load -run Load ./tests -v
//
// LOAD_WORKERS and LOAD_WORKSPACES set the scale, workers and workspaces
// per worker.
package tests

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func scale(name string, fallback int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil && n > 0 {
		return n
	}
	return fallback
}

// copies inserts n workspaces like the given one, running on worker, and
// returns their ids.
func (e *env) copies(of, worker string, n int) []string {
	e.t.Helper()
	rows, err := e.app.Deps.Pool.Query(e.ctx, `SELECT column_name FROM information_schema.columns
		WHERE table_name = 'workspaces' AND table_schema = current_schema() AND column_name NOT IN ('id', 'name', 'worker_id')`)
	if err != nil {
		e.t.Fatal(err)
	}
	var columns []string
	for rows.Next() {
		var c string
		_ = rows.Scan(&c)
		columns = append(columns, c)
	}
	rows.Close()
	list := strings.Join(columns, ", ")
	var ids []string
	err = e.app.Deps.Pool.QueryRow(e.ctx, fmt.Sprintf(`
		WITH made AS (
			INSERT INTO workspaces (id, name, worker_id, %[1]s)
			SELECT substr(md5(random()::text || i), 1, 10), 'load-' || substr(md5(random()::text || i), 1, 12), $2, %[1]s
			FROM workspaces, generate_series(1, $3) AS i WHERE id = $1
			RETURNING id
		) SELECT array_agg(id) FROM made`, list), of, worker, n).Scan(&ids)
	if err != nil {
		e.t.Fatal(err)
	}
	return ids
}

// After a control plane restart every agent reconnects at once: the
// snapshots are compared within seconds, and only what differs is applied.
func TestLoadReconnectingWorkersApplyOnlyWhatDiffers(t *testing.T) {
	workers, perWorker := scale("LOAD_WORKERS", 10), scale("LOAD_WORKSPACES", 1000)
	e := setup(t)
	alice, template := e.alice(), e.template()
	var enrolledWorkers []enrolled
	for i := range workers {
		enrolledWorkers = append(enrolledWorkers, e.enroll(fmt.Sprintf("load-%d", i), fmt.Sprintf("ws%d.example.org", i)))
	}
	model := e.workspace(alice, template, map[string]any{"worker_id": enrolledWorkers[0].id})["id"].(string)
	e.reconcile()
	var generation uint64
	_ = e.app.Deps.Pool.QueryRow(e.ctx, "SELECT generation FROM workspaces WHERE id = $1", model).Scan(&generation)
	spec := enrolledWorkers[0].workspace(model)
	for _, w := range enrolledWorkers {
		w.stop()
		ids := e.copies(model, w.id, perWorker)
		w.FakeDriver.mu.Lock()
		for _, id := range ids {
			w.workspaces[id] = spec
			w.generations[id] = generation
		}
		w.FakeDriver.mu.Unlock()
	}
	e.exec("UPDATE workspaces SET phase = 'running', observed_generation = generation, reconcile_at = NULL")
	// One workspace per worker lost its objects while the links were down.
	for _, w := range enrolledWorkers {
		w.FakeDriver.mu.Lock()
		for id := range w.workspaces {
			if id != model {
				delete(w.workspaces, id)
				break
			}
		}
		w.FakeDriver.mu.Unlock()
	}

	started := time.Now()
	before := 0
	for _, w := range enrolledWorkers {
		before += w.applied()
		_, stop := e.runAgent(w.token, w.agent.Instance, w.agent.Domain, w.fakeCluster)
		defer stop()
	}
	e.eventually("every lost workspace is due", func() bool {
		var due int
		_ = e.app.Deps.Pool.QueryRow(e.ctx, "SELECT count(*) FROM workspaces WHERE reconcile_at IS NOT NULL").Scan(&due)
		return due >= workers
	})
	compared := time.Since(started)
	e.reconcile()
	after := 0
	for _, w := range enrolledWorkers {
		after += w.applied()
	}
	t.Logf("%d workers × %d workspaces: snapshots compared in %s, %d commands after", workers, perWorker, compared, after-before)
	if after-before != workers {
		t.Fatalf("%d commands after the reconnect, want the %d that differed", after-before, workers)
	}
}
