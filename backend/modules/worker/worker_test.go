package worker

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/modules/worker/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

func TestNudgeRevisionsWakesSessionsNonBlocking(t *testing.T) {
	s1 := &session{tellCh: make(chan struct{}, 1)}
	s2 := &session{tellCh: make(chan struct{}, 1)}
	w := &Workers{sessions: map[*session]struct{}{s1: {}, s2: {}}}

	// Multiple nudges coalesce into one signal without blocking.
	w.NudgeRevisions()
	w.NudgeRevisions()

	for i, s := range []*session{s1, s2} {
		select {
		case <-s.tellCh:
		default:
			t.Fatalf("session %d was not woken", i)
		}
		select {
		case <-s.tellCh:
			t.Fatalf("session %d received duplicate wake", i)
		default:
		}
	}
}

func TestStateCacheAndInvalidation(t *testing.T) {
	id := uuid.New()
	w := &Workers{
		stateCache: store.StateRow{InstallationID: id, Epoch: 42},
		stateAt:    time.Now(),
	}
	got, err := w.state(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.InstallationID != id || got.Epoch != 42 {
		t.Fatalf("got %+v, want epoch 42", got)
	}

	w.invalidateState()
	w.stateMu.Lock()
	cleared := w.stateAt.IsZero()
	w.stateMu.Unlock()
	if !cleared {
		t.Fatal("invalidateState did not clear stateAt")
	}
}

func TestLoadOfUsesLoadOneAndFallsBackToLoad(t *testing.T) {
	target := uuid.New()
	other := uuid.New()
	var fullWorkspaceCalled, singleWorkspaceCalled, fullVolumeCalled int

	w := &Workers{}
	w.Resource(Resource{
		Kind: "workspace",
		Load: func(context.Context, db.DBTX) (map[uuid.UUID]Load, error) {
			fullWorkspaceCalled++
			return map[uuid.UUID]Load{target: {Count: 99}}, nil
		},
		LoadOne: func(_ context.Context, _ db.DBTX, id uuid.UUID) (Load, error) {
			singleWorkspaceCalled++
			if id != target {
				t.Fatalf("unexpected worker id %s", id)
			}
			return Load{Count: 3, Running: 2, CPUm: 1000}, nil
		},
	})
	w.Resource(Resource{
		Kind: "volume",
		Load: func(context.Context, db.DBTX) (map[uuid.UUID]Load, error) {
			fullVolumeCalled++
			return map[uuid.UUID]Load{target: {Count: 5}, other: {Count: 7}}, nil
		},
	})

	wsLoad, err := w.loadOf(context.Background(), nil, "workspace", target)
	if err != nil {
		t.Fatal(err)
	}
	if wsLoad.Count != 3 || wsLoad.Running != 2 || wsLoad.CPUm != 1000 {
		t.Fatalf("got %+v, want {Count:3 Running:2 CPUm:1000}", wsLoad)
	}
	if singleWorkspaceCalled != 1 || fullWorkspaceCalled != 0 || fullVolumeCalled != 0 {
		t.Fatalf("calls: singleWs=%d fullWs=%d fullVol=%d", singleWorkspaceCalled, fullWorkspaceCalled, fullVolumeCalled)
	}

	all, err := w.loadsOf(context.Background(), nil, target)
	if err != nil {
		t.Fatal(err)
	}
	if all["workspace"].Count != 3 || all["volume"].Count != 5 {
		t.Fatalf("got %+v", all)
	}
	if singleWorkspaceCalled != 2 || fullWorkspaceCalled != 0 || fullVolumeCalled != 1 {
		t.Fatalf("calls after loadsOf: singleWs=%d fullWs=%d fullVol=%d", singleWorkspaceCalled, fullWorkspaceCalled, fullVolumeCalled)
	}
}

func TestDrainStatusParsing(t *testing.T) {
	for _, empty := range [][]byte{nil, []byte(""), []byte("{}"), []byte("null")} {
		got, err := drainStatusOf(empty)
		if err != nil || got != nil {
			t.Fatalf("empty %q: got %+v, err=%v", empty, got, err)
		}
	}
	got, err := drainStatusOf([]byte(`{"phase":"archiving","workspaces_remaining":0,"volumes_remaining":3}`))
	if err != nil || got == nil || got.Phase != "archiving" || got.VolumesRemaining != 3 {
		t.Fatalf("unexpected parsed drain status: %+v, err=%v", got, err)
	}
}

type fakeDrainStore struct {
	state    string
	raw      []byte
	enqueued int
	finished int
}

func (f *fakeDrainStore) ops() drainOps {
	return drainOps{
		inTx: func(_ context.Context, fn func(tx *db.Tx) error) error {
			return fn(nil)
		},
		lock: func(_ context.Context, _ *db.Tx, _ uuid.UUID) (string, []byte, bool, error) {
			return f.state, f.raw, f.state != "", nil
		},
		setStatus: func(_ context.Context, _ *db.Tx, _ uuid.UUID, raw []byte) error {
			f.raw = append([]byte(nil), raw...)
			return nil
		},
		finish: func(_ context.Context, _ *db.Tx, _ uuid.UUID, raw []byte) error {
			f.state = "maintenance"
			f.raw = append([]byte(nil), raw...)
			f.finished++
			return nil
		},
		enqueue: func(_ context.Context, _ *db.Tx, _ uuid.UUID, _ time.Time) error {
			f.enqueued++
			return nil
		},
	}
}

func (f *fakeDrainStore) status(t *testing.T) *DrainStatus {
	t.Helper()
	s, err := drainStatusOf(f.raw)
	if err != nil {
		t.Fatalf("parse status: %v", err)
	}
	return s
}

func drainJobFor(t *testing.T, id uuid.UUID, attempt int32) *jobs.Job {
	t.Helper()
	raw, err := json.Marshal(map[string]uuid.UUID{"worker_id": id})
	if err != nil {
		t.Fatal(err)
	}
	return &jobs.Job{Kind: drainJob, Payload: raw, Attempt: attempt}
}

func TestRunDrainTransitionsAndFailureEscape(t *testing.T) {
	id := uuid.New()

	t.Run("evicting to archiving to done", func(t *testing.T) {
		st := &fakeDrainStore{state: "draining"}
		wsRemaining, volRemaining := int64(2), int64(3)
		w := &Workers{}
		w.Resource(Resource{
			Kind: worker.Workspace,
			Drain: func(context.Context, *db.Tx, uuid.UUID) (DrainResult, error) {
				return DrainResult{Remaining: wsRemaining}, nil
			},
		})
		w.Resource(Resource{
			Kind: worker.Volume,
			Drain: func(context.Context, *db.Tx, uuid.UUID) (DrainResult, error) {
				return DrainResult{Remaining: volRemaining}, nil
			},
		})

		// Tick 1: workspaces still stopping -> evicting + re-enqueue.
		job := drainJobFor(t, id, 1)
		if err := w.runDrainWith(t.Context(), job, st.ops()); err != nil {
			t.Fatal(err)
		}
		if st.state != "draining" || st.enqueued != 1 || st.finished != 0 || st.status(t).Phase != "evicting" {
			t.Fatalf("after evicting tick: state=%s enq=%d fin=%d status=%+v", st.state, st.enqueued, st.finished, st.status(t))
		}

		// Tick 2: workspaces stopped, volumes still archiving -> archiving + re-enqueue.
		wsRemaining = 0
		if err := w.runDrainWith(t.Context(), drainJobFor(t, id, 1), st.ops()); err != nil {
			t.Fatal(err)
		}
		if st.state != "draining" || st.enqueued != 2 || st.finished != 0 || st.status(t).Phase != "archiving" {
			t.Fatalf("after archiving tick: state=%s enq=%d fin=%d status=%+v", st.state, st.enqueued, st.finished, st.status(t))
		}

		// Tick 3: volumes archived -> done and returned to maintenance.
		volRemaining = 0
		if err := w.runDrainWith(t.Context(), drainJobFor(t, id, 1), st.ops()); err != nil {
			t.Fatal(err)
		}
		if st.state != "maintenance" || st.enqueued != 2 || st.finished != 1 || st.status(t).Phase != "done" || st.status(t).FinishedAt == nil {
			t.Fatalf("after done tick: state=%s enq=%d fin=%d status=%+v", st.state, st.enqueued, st.finished, st.status(t))
		}
	})

	t.Run("workspace blocked returns worker to maintenance", func(t *testing.T) {
		st := &fakeDrainStore{state: "draining"}
		volCalled := false
		w := &Workers{}
		w.Resource(Resource{
			Kind: worker.Workspace,
			Drain: func(context.Context, *db.Tx, uuid.UUID) (DrainResult, error) {
				return DrainResult{Remaining: 1, Blocked: "1 workspace(s) failed to stop"}, nil
			},
		})
		w.Resource(Resource{
			Kind: worker.Volume,
			Drain: func(context.Context, *db.Tx, uuid.UUID) (DrainResult, error) {
				volCalled = true
				return DrainResult{}, nil
			},
		})
		if err := w.runDrainWith(t.Context(), drainJobFor(t, id, 1), st.ops()); err != nil {
			t.Fatal(err)
		}
		if volCalled {
			t.Fatal("volume drain should not run when workspace drain is blocked")
		}
		if st.state != "maintenance" || st.finished != 1 || st.status(t).Phase != "failed" || st.status(t).Error == "" {
			t.Fatalf("unexpected state after workspace block: state=%s status=%+v", st.state, st.status(t))
		}
	})

	t.Run("storage blocked returns worker to maintenance", func(t *testing.T) {
		st := &fakeDrainStore{state: "draining"}
		w := &Workers{}
		w.Resource(Resource{
			Kind: worker.Workspace,
			Drain: func(context.Context, *db.Tx, uuid.UUID) (DrainResult, error) {
				return DrainResult{Remaining: 0}, nil
			},
		})
		w.Resource(Resource{
			Kind: worker.Volume,
			Drain: func(context.Context, *db.Tx, uuid.UUID) (DrainResult, error) {
				return DrainResult{Remaining: 2, Blocked: "object storage is not configured"}, nil
			},
		})
		if err := w.runDrainWith(t.Context(), drainJobFor(t, id, 1), st.ops()); err != nil {
			t.Fatal(err)
		}
		if st.state != "maintenance" || st.finished != 1 || st.status(t).Phase != "failed" || st.status(t).VolumesRemaining != 2 {
			t.Fatalf("unexpected state after storage block: state=%s status=%+v", st.state, st.status(t))
		}
	})

	t.Run("non-draining worker is a no-op", func(t *testing.T) {
		st := &fakeDrainStore{state: "maintenance"}
		called := false
		w := &Workers{}
		w.Resource(Resource{
			Kind: worker.Workspace,
			Drain: func(context.Context, *db.Tx, uuid.UUID) (DrainResult, error) {
				called = true
				return DrainResult{}, nil
			},
		})
		if err := w.runDrainWith(t.Context(), drainJobFor(t, id, 1), st.ops()); err != nil {
			t.Fatal(err)
		}
		if called || st.enqueued != 0 || st.finished != 0 {
			t.Fatalf("expected no-op: called=%v enq=%d fin=%d", called, st.enqueued, st.finished)
		}
	})

	t.Run("permanent error escapes draining back to maintenance", func(t *testing.T) {
		st := &fakeDrainStore{state: "draining"}
		w := &Workers{}
		w.Resource(Resource{
			Kind: worker.Workspace,
			Drain: func(context.Context, *db.Tx, uuid.UUID) (DrainResult, error) {
				return DrainResult{}, apierr.NotFound("not_found", "gone")
			},
		})
		err := w.runDrainWith(t.Context(), drainJobFor(t, id, 1), st.ops())
		if err == nil || !w.classify(err).Permanent {
			t.Fatalf("expected permanent error, got %v", err)
		}
		if st.state != "maintenance" || st.finished != 1 || st.status(t).Phase != "failed" || st.status(t).Error != "gone" {
			t.Fatalf("worker wedged in draining: state=%s status=%+v", st.state, st.status(t))
		}
	})

	t.Run("transient error retries then escapes draining on final attempt", func(t *testing.T) {
		st := &fakeDrainStore{state: "draining"}
		w := &Workers{}
		w.Resource(Resource{
			Kind: worker.Volume,
			Drain: func(context.Context, *db.Tx, uuid.UUID) (DrainResult, error) {
				return DrainResult{}, errors.New("db timeout")
			},
		})
		// Attempt 1: retryable, stays draining.
		if err := w.runDrainWith(t.Context(), drainJobFor(t, id, 1), st.ops()); err == nil || w.classify(err).Permanent {
			t.Fatalf("attempt 1 should return retryable error, got %v", err)
		}
		if st.state != "draining" || st.finished != 0 {
			t.Fatalf("attempt 1 should stay draining: state=%s fin=%d", st.state, st.finished)
		}
		// Final attempt: escapes draining back to maintenance.
		if err := w.runDrainWith(t.Context(), drainJobFor(t, id, drainMaxAttempts), st.ops()); err == nil || !w.classify(err).Permanent {
			t.Fatalf("final attempt should return permanent error, got %v", err)
		}
		if st.state != "maintenance" || st.finished != 1 || st.status(t).Phase != "failed" {
			t.Fatalf("final attempt wedged in draining: state=%s status=%+v", st.state, st.status(t))
		}
	})
}

func TestResolveResumeState(t *testing.T) {
	str := func(s string) *string { return &s }

	cases := []struct {
		name    string
		in      *WorkerResume
		want    string
		wantErr bool
	}{
		{name: "nil body defaults to active", in: nil, want: "active"},
		{name: "nil state defaults to active", in: &WorkerResume{}, want: "active"},
		{name: "active", in: &WorkerResume{State: str("active")}, want: "active"},
		{name: "cordoned", in: &WorkerResume{State: str("cordoned")}, want: "cordoned"},
		{name: "empty string rejected", in: &WorkerResume{State: str("")}, wantErr: true},
		{name: "maintenance rejected", in: &WorkerResume{State: str("maintenance")}, wantErr: true},
		{name: "draining rejected", in: &WorkerResume{State: str("draining")}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveResumeState(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("resolveResumeState(%+v) = %q, want error", tc.in, got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("resolveResumeState(%+v) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
			}
		})
	}
}
