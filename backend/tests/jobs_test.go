package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
)

// probe is a job kind whose behaviour a test controls.
type probe struct {
	runs atomic.Int32
	run  func(ctx context.Context, job *jobs.Job) error
}

func (e *env) probe(name string, kind jobs.Kind, run func(ctx context.Context, job *jobs.Job) error) *probe {
	p := &probe{run: run}
	kind.Name = name
	kind.Run = func(ctx context.Context, job *jobs.Job) error {
		p.runs.Add(1)
		return p.run(ctx, job)
	}
	e.app.Jobs.Register(kind)
	return p
}

func (e *env) enqueue(kind string, payload any, opts jobs.Options) int64 {
	e.t.Helper()
	var id int64
	err := db.In(e.ctx, e.app.Deps.Pool, func(tx *db.Tx) (err error) {
		id, err = e.app.Jobs.Enqueue(e.ctx, tx, kind, payload, opts)
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *env) job(id int64) response {
	e.t.Helper()
	r := e.GET(fmt.Sprintf("/v1/jobs/%d", id), e.admin())
	expect(e.t, r.status, http.StatusOK, r.body)
	return r
}

// due makes every queued job due now, skipping its backoff.
func (e *env) due() {
	e.exec("UPDATE jobs SET run_at = now() WHERE status = 'queued'")
}

func TestCore_JobRunsAndRecordsItsResult(t *testing.T) {
	e := setup(t)
	p := e.probe("test.echo", jobs.Kind{}, func(_ context.Context, job *jobs.Job) error {
		in, err := jobs.Decode[map[string]string](job)
		job.Result = in
		return err
	})
	id := e.enqueue("test.echo", map[string]string{"hello": "world"}, jobs.Options{})
	n, err := e.app.Jobs.RunOnce(e.ctx)
	expect(t, err, nil)
	expect(t, n, 1)
	expect(t, p.runs.Load(), int32(1))
	r := e.job(id)
	expect(t, r.get("status").(string), "succeeded")
	expect(t, r.get("result", "hello").(string), "world")
	expect(t, r.get("attempts").(json.Number).String(), "1")
}

func TestCore_FailingJobIsRetriedThenFails(t *testing.T) {
	e := setup(t)
	e.probe("test.flaky", jobs.Kind{MaxAttempts: 3}, func(context.Context, *jobs.Job) error {
		return errors.New("boom")
	})
	id := e.enqueue("test.flaky", nil, jobs.Options{})
	for attempt := 1; attempt <= 3; attempt++ {
		e.due()
		n, _ := e.app.Jobs.RunOnce(e.ctx)
		expect(t, n, 1)
		r := e.job(id)
		want := "queued"
		if attempt == 3 {
			want = "failed"
		}
		expect(t, r.get("status").(string), want, attempt)
		expect(t, r.get("error").(string), "boom")
	}
	// A person retries it: all attempts are available again.
	admin := e.admin()
	r := e.POST(fmt.Sprintf("/v1/jobs/%d/retry", id), admin, nil)
	expect(t, r.status, http.StatusOK, r.body)
	expect(t, r.get("status").(string), "queued")
	expect(t, r.get("attempts").(json.Number).String(), "0")
	r = e.POST(fmt.Sprintf("/v1/jobs/%d/retry", id), admin, nil)
	expect(t, r.status, http.StatusConflict, r.body)
}

func TestCore_PermanentErrorIsNotRetried(t *testing.T) {
	extended(t)
	e := setup(t)
	e.probe("test.permanent", jobs.Kind{}, func(context.Context, *jobs.Job) error {
		return apierr.Permanent(errors.New("bad payload"))
	})
	id := e.enqueue("test.permanent", nil, jobs.Options{})
	_, _ = e.app.Jobs.RunOnce(e.ctx)
	expect(t, e.job(id).get("status").(string), "failed")
}

func TestCore_JobOfCrashedReplicaRunsAgainAndStaleOutcomeDropped(t *testing.T) {
	e := setup(t)
	e.probe("test.ok", jobs.Kind{}, func(_ context.Context, job *jobs.Job) error {
		job.Result = job.Attempt
		return nil
	})
	id := e.enqueue("test.ok", nil, jobs.Options{})
	claimed, err := e.app.Jobs.Claim(e.ctx, 10)
	if err != nil || len(claimed) != 1 {
		t.Fatal(claimed, err)
	}
	// The replica stalls past its lease; another one takes the job over.
	e.exec("UPDATE jobs SET lease_until = now() - interval '1 second'")
	n, _ := e.app.Jobs.RunOnce(e.ctx)
	expect(t, n, 1)
	expect(t, e.job(id).get("result").(json.Number).String(), "2")
	// The first replica wakes up and finishes: its outcome must not count.
	expect(t, e.app.Jobs.Process(e.ctx, claimed[0]), nil)
	r := e.job(id)
	expect(t, r.get("status").(string), "succeeded")
	expect(t, r.get("result").(json.Number).String(), "2")
}

func TestCore_JobWhoseAttemptsAllCrashedIsAbandoned(t *testing.T) {
	e := setup(t)
	p := e.probe("test.crash", jobs.Kind{MaxAttempts: 2}, func(context.Context, *jobs.Job) error { return nil })
	id := e.enqueue("test.crash", nil, jobs.Options{})
	for range 2 {
		if _, err := e.app.Jobs.Claim(e.ctx, 10); err != nil {
			t.Fatal(err)
		}
		e.exec("UPDATE jobs SET lease_until = now() - interval '1 second'")
	}
	_, _ = e.app.Jobs.RunOnce(e.ctx)
	expect(t, p.runs.Load(), int32(0))
	r := e.job(id)
	expect(t, r.get("status").(string), "failed")
}

func TestCore_CancellingRunningJobInterruptsIt(t *testing.T) {
	e := setup(t)
	started := make(chan struct{})
	e.probe("test.slow", jobs.Kind{}, func(ctx context.Context, _ *jobs.Job) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	id := e.enqueue("test.slow", nil, jobs.Options{})
	done := make(chan struct{})
	go func() {
		_, _ = e.app.Jobs.RunOnce(e.ctx)
		close(done)
	}()
	<-started
	r := e.POST(fmt.Sprintf("/v1/jobs/%d/cancel", id), e.admin(), nil)
	expect(t, r.status, http.StatusOK, r.body)
	select {
	case <-done:
	case <-time.After(2 * jobs.Lease):
		t.Fatal("the job was not interrupted")
	}
	expect(t, e.job(id).get("status").(string), "cancelled")
}

func TestCore_SchedulePutsOneRunOnTheQueueAcrossReplicas(t *testing.T) {
	e := setup(t)
	e.probe("test.tick", jobs.Kind{Every: time.Hour}, func(context.Context, *jobs.Job) error { return nil })
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := e.app.Jobs.Schedule(e.ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	admin := e.admin()
	r := e.GET("/v1/jobs?kind=test.tick", admin)
	expect(t, r.get("total").(json.Number).String(), "1")
	queued := r.get("items", 0, "id").(json.Number).String()
	// Running it by hand while that run is pending returns the same run, brought forward.
	e.exec("UPDATE jobs SET run_at = now() + interval '1 hour' WHERE kind = 'test.tick'")
	r = e.POST("/v1/job-kinds/test.tick/run", admin, nil)
	expect(t, r.status, http.StatusOK, r.body)
	expect(t, r.get("id").(json.Number).String(), queued)
	runAt, err := time.Parse(time.RFC3339, r.get("run_at").(string))
	if err != nil || runAt.After(time.Now().Add(time.Minute)) {
		t.Fatalf("the run is due at %v, %v", runAt, err)
	}
}

func TestCore_ScheduleCanBeRetunedAndDisabled(t *testing.T) {
	extended(t)
	e := setup(t)
	e.probe("test.tick", jobs.Kind{Every: time.Hour}, func(context.Context, *jobs.Job) error { return nil })
	admin := e.admin()
	r := e.PATCH("/v1/job-kinds/test.tick", admin, map[string]any{"interval_s": 60, "enabled": false})
	expect(t, r.status, http.StatusOK, r.body)
	expect(t, r.get("schedule", "interval_s").(json.Number).String(), "60")
	expect(t, r.get("schedule", "enabled").(bool), false)
	if err := e.app.Jobs.Schedule(e.ctx); err != nil {
		t.Fatal(err)
	}
	expect(t, e.GET("/v1/jobs?kind=test.tick", admin).get("total").(json.Number).String(), "0")
	r = e.PATCH("/v1/job-kinds/test.tick", admin, map[string]any{"interval_s": nil})
	expect(t, r.get("schedule", "interval_s").(json.Number).String(), "3600")
}

func TestCore_OnlyManualKindsCanBeEnqueuedByHand(t *testing.T) {
	extended(t)
	e := setup(t)
	e.probe("test.manual", jobs.Kind{Manual: true}, func(context.Context, *jobs.Job) error { return nil })
	e.probe("test.internal", jobs.Kind{}, func(context.Context, *jobs.Job) error { return nil })
	admin := e.admin()
	r := e.POST("/v1/jobs", admin, map[string]any{"kind": "test.manual", "payload": map[string]any{"a": 1}})
	expect(t, r.status, http.StatusCreated, r.body)
	expect(t, e.POST("/v1/jobs", admin, map[string]any{"kind": "test.internal"}).status, http.StatusBadRequest)
	alice := e.alice()
	expect(t, e.GET("/v1/jobs", alice).status, http.StatusForbidden)
}

// A keyed job triggered while one of its key runs is queued behind it, so
// that what the trigger asks for, e.g. files taken again, is not lost.
func TestCore_TriggerWhileItsJobRunsIsKept(t *testing.T) {
	e := setup(t)
	started, release := make(chan struct{}), make(chan struct{})
	first := true
	e.probe("test.keyed", jobs.Kind{}, func(context.Context, *jobs.Job) error {
		if first {
			first = false
			close(started)
			<-release
		}
		return nil
	})
	id := e.enqueue("test.keyed", nil, jobs.Options{Key: "k"})
	done := make(chan struct{})
	go func() {
		_, _ = e.app.Jobs.RunOnce(e.ctx)
		close(done)
	}()
	<-started
	again := e.enqueue("test.keyed", nil, jobs.Options{Key: "k"})
	if again == id {
		t.Fatal("the trigger was merged into the running job")
	}
	// Another of the key stays merged into the queued one.
	expect(t, e.enqueue("test.keyed", nil, jobs.Options{Key: "k"}), again)
	// It waits for the running one: no two of a key run at once.
	n, err := e.app.Jobs.RunOnce(e.ctx)
	expect(t, n, 0, err)
	close(release)
	<-done
	n, err = e.app.Jobs.RunOnce(e.ctx)
	expect(t, n, 1, err)
	expect(t, e.job(again).get("status").(string), "succeeded")
}

// A slow job holds its slot only: the others run meanwhile.
func TestCore_SlowJobHoldsUpNoOther(t *testing.T) {
	extended(t)
	e := setup(t)
	started, release := make(chan struct{}), make(chan struct{})
	e.probe("test.slow", jobs.Kind{}, func(ctx context.Context, _ *jobs.Job) error {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	})
	quick := e.probe("test.quick", jobs.Kind{}, func(context.Context, *jobs.Job) error { return nil })
	e.enqueue("test.slow", nil, jobs.Options{})
	run, stop := context.WithCancel(e.ctx)
	ran := make(chan struct{})
	go func() {
		e.app.Jobs.Run(run)
		close(ran)
	}()
	<-started
	e.enqueue("test.quick", nil, jobs.Options{})
	if err := e.app.Jobs.Wake(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.eventually("the quick job runs beside the slow one", func() bool { return quick.runs.Load() > 0 })
	close(release)
	stop()
	<-ran
}

// A replica that stops hands its running jobs back, their attempt unspent,
// for another to run at once.
func TestCore_StoppingReplicaHandsItsJobsBack(t *testing.T) {
	e := setup(t)
	started := make(chan struct{})
	e.probe("test.stuck", jobs.Kind{}, func(ctx context.Context, _ *jobs.Job) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	id := e.enqueue("test.stuck", nil, jobs.Options{})
	e.app.Jobs.Grace = 100 * time.Millisecond
	run, stop := context.WithCancel(e.ctx)
	ran := make(chan struct{})
	go func() {
		e.app.Jobs.Run(run)
		close(ran)
	}()
	<-started
	stop()
	select {
	case <-ran:
	case <-time.After(30 * time.Second):
		t.Fatal("the runner did not stop")
	}
	r := e.job(id)
	expect(t, r.get("status").(string), "queued")
	expect(t, r.get("attempts").(json.Number).String(), "0")
}

// A keyed job that fails, or is handed back, while a job of its key was
// queued meanwhile ends, and the queued one does the work: a key holds one
// queued job at most.
func TestCore_JobQueuedBehindItsKeyTakesOverItsRetry(t *testing.T) {
	e := setup(t)
	var successor atomic.Int64
	e.probe("test.keyed", jobs.Kind{}, func(context.Context, *jobs.Job) error {
		if successor.Load() == 0 {
			successor.Store(e.enqueue("test.keyed", nil, jobs.Options{Key: "k"}))
			return errors.New("try again")
		}
		return nil
	})
	first := e.enqueue("test.keyed", nil, jobs.Options{Key: "k"})
	_, _ = e.app.Jobs.RunOnce(e.ctx)
	failed := e.job(first)
	expect(t, failed.get("status").(string), "failed")
	expect(t, strings.Contains(failed.get("error").(string), "queued meanwhile"), true)
	expect(t, e.job(successor.Load()).get("status").(string), "queued")
	_, _ = e.app.Jobs.RunOnce(e.ctx)
	expect(t, e.job(successor.Load()).get("status").(string), "succeeded")
}
