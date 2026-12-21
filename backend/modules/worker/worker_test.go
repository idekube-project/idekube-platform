package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/worker/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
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

func TestValidateWorkerDomain(t *testing.T) {
	for _, ok := range []string{"", "localhost", "ws.example.com", "a-1.b-2.example.test"} {
		if err := validateWorkerDomain(ok); err != nil {
			t.Errorf("validateWorkerDomain(%q) unexpected error: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"attacker.com@internal.svc", "example.com/path", "example.com:8080",
		"example.com?x=1", "example.com#frag", "169.254.169.254", "127.0.0.1",
		"bad..example.com", "-bad.example.com", "bad-.example.com", "bad_label.example.com",
		"has space.example.com", strings.Repeat("a", 64) + ".example.com",
		strings.Repeat("a.", 127) + "com",
	} {
		if err := validateWorkerDomain(bad); err == nil {
			t.Errorf("validateWorkerDomain(%q) = nil, want error", bad)
		}
	}
}

func TestParseAgentEpoch(t *testing.T) {
	reason := "the control plane's state, of epoch 5, is older than this worker saw, of epoch 42: its database may have been restored"
	got, ok := parseAgentEpoch(reason)
	if !ok || got != 42 {
		t.Fatalf("parseAgentEpoch = (%d, %v), want (42, true)", got, ok)
	}
	if got, ok := parseAgentEpoch(worker.ManualMaintenance); ok || got != 0 {
		t.Fatalf("manual maintenance should not parse an epoch: (%d, %v)", got, ok)
	}
	// Malicious INT64_MAX or implausibly far-ahead epochs must be rejected so
	// recovery cannot overflow bigint or inflate epochs platform-wide.
	if got, ok := boundAgentEpoch(math.MaxInt64, 100); ok || got != 0 {
		t.Fatalf("boundAgentEpoch(INT64_MAX) = (%d, %v), want rejected", got, ok)
	}
	if got, ok := boundAgentEpoch(maxAgentEpoch+1, 100); ok || got != 0 {
		t.Fatalf("boundAgentEpoch(maxAgentEpoch+1) = (%d, %v), want rejected", got, ok)
	}
	if got, ok := boundAgentEpoch(100+maxAgentEpochLead+1, 100); ok || got != 0 {
		t.Fatalf("boundAgentEpoch(current+lead+1) = (%d, %v), want rejected", got, ok)
	}
	if got, ok := boundAgentEpoch(0, 100); ok || got != 0 {
		t.Fatalf("boundAgentEpoch(0) = (%d, %v), want rejected", got, ok)
	}
	if got, ok := boundAgentEpoch(100+maxAgentEpochLead, 100); !ok || got != 100+maxAgentEpochLead {
		t.Fatalf("boundAgentEpoch(current+lead) = (%d, %v), want accepted", got, ok)
	}
	if got, ok := boundAgentEpoch(150, 100); !ok || got != 150 {
		t.Fatalf("boundAgentEpoch(150, 100) = (%d, %v), want (150, true)", got, ok)
	}
}

func TestAskLaneSeparatesAuthorizeSidecarAndBackground(t *testing.T) {
	w := &Workers{
		authAsking:    make(chan struct{}, 64),
		sidecarAsking: make(chan struct{}, 48),
		bgAsking:      make(chan struct{}, 4),
	}
	if lane, name := w.askLane(&workerv1.Authorize{}); lane != w.authAsking || name != "auth" {
		t.Fatalf("Authorize lane = (%v, %q), want authAsking/auth", lane, name)
	}
	if lane, name := w.askLane(&workerv1.Sidecar{}); lane != w.sidecarAsking || name != "sidecar" {
		t.Fatalf("Sidecar lane = (%v, %q), want sidecarAsking/sidecar", lane, name)
	}
	for _, msg := range []proto.Message{&workerv1.Usage{}, &workerv1.Activity{}, &workerv1.MeterReport{}} {
		if lane, name := w.askLane(msg); lane != w.bgAsking || name != "bg" {
			t.Fatalf("%T lane = (%v, %q), want bgAsking/bg", msg, lane, name)
		}
	}
	if got := sidecarAskers(nil); got < 48 {
		t.Fatalf("sidecarAskers(nil) = %d, want >= 48", got)
	}
}

func workerMetricValue(t *testing.T, reg *prometheus.Registry, name, lane string) float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	for _, fam := range families {
		if fam.GetName() != name {
			continue
		}
		for _, m := range fam.GetMetric() {
			for _, p := range m.GetLabel() {
				if p.GetName() == "lane" && p.GetValue() == lane {
					if g := m.GetGauge(); g != nil {
						return g.GetValue()
					}
					if c := m.GetCounter(); c != nil {
						return c.GetValue()
					}
				}
			}
		}
	}
	return 0
}

func TestSidecarLaneSurvivesSaturatedBackgroundAndExportsMetrics(t *testing.T) {
	reg := prometheus.NewRegistry()
	inFlight := prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "idekube_worker_ask_in_flight"}, []string{"lane"})
	rejected := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "idekube_worker_ask_rejected_total"}, []string{"lane"})
	reg.MustRegister(inFlight, rejected)

	w := &Workers{
		handlers:      map[protoreflect.FullName]handler{},
		authAsking:    make(chan struct{}, 64),
		sidecarAsking: make(chan struct{}, 48),
		bgAsking:      make(chan struct{}, 2),
		askInFlight:   inFlight,
		askRejected:   rejected,
	}

	bgStarted := make(chan struct{}, 2)
	bgRelease := make(chan struct{})
	Serve(w, func(ctx context.Context, _ uuid.UUID, _ *workerv1.Usage) (proto.Message, error) {
		bgStarted <- struct{}{}
		select {
		case <-bgRelease:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return nil, nil
	})

	sidecarEntered := make(chan struct{}, 48)
	sidecarRelease := make(chan struct{})
	Serve(w, func(ctx context.Context, _ uuid.UUID, req *workerv1.Sidecar) (*workerv1.SidecarConfig, error) {
		sidecarEntered <- struct{}{}
		select {
		case <-sidecarRelease:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &workerv1.SidecarConfig{Revision: 1}, nil
	})

	s := &session{workers: w, worker: uuid.New(), greeted: true}

	// Saturate all 2 bgAsking slots with blocking Usage requests.
	var bgWG sync.WaitGroup
	for i := range 2 {
		bgWG.Go(func() {
			_, _ = s.handle(t.Context(), &workerv1.Frame{Id: uint64(i + 1), Body: &workerv1.Frame_Usage{Usage: &workerv1.Usage{}}})
		})
	}
	<-bgStarted
	<-bgStarted

	// A 3rd bg request must be rejected busy and increment the bg rejection counter.
	if _, err := s.handle(t.Context(), &workerv1.Frame{Id: 99, Body: &workerv1.Frame_Usage{Usage: &workerv1.Usage{}}}); !errors.Is(err, link.ErrBusy) {
		t.Fatalf("3rd bg request err = %v, want link.ErrBusy", err)
	}
	if got := workerMetricValue(t, reg, "idekube_worker_ask_rejected_total", "bg"); got != 1 {
		t.Fatalf("bg rejected counter = %v, want 1", got)
	}

	// All 48 concurrent Sidecar requests must proceed simultaneously despite saturated bg lane.
	var scWG sync.WaitGroup
	errs := make(chan error, 48)
	for i := range 48 {
		scWG.Go(func() {
			reply, err := s.handle(t.Context(), &workerv1.Frame{
				Id:   uint64(100 + i),
				Body: &workerv1.Frame_Sidecar{Sidecar: &workerv1.Sidecar{Workspace: fmt.Sprintf("ws-%d", i)}},
			})
			if err != nil {
				errs <- err
				return
			}
			if reply.GetSidecarConfig().GetRevision() != 1 {
				errs <- fmt.Errorf("unexpected reply: %v", reply)
			}
		})
	}
	for range 48 {
		select {
		case <-sidecarEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("48 concurrent Sidecar asks did not all enter sidecarAsking lane")
		}
	}
	if got := workerMetricValue(t, reg, "idekube_worker_ask_in_flight", "sidecar"); got != 48 {
		t.Fatalf("sidecar in-flight gauge = %v, want 48", got)
	}
	close(sidecarRelease)
	scWG.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("sidecar ask failed: %v", err)
	}
	if got := workerMetricValue(t, reg, "idekube_worker_ask_in_flight", "sidecar"); got != 0 {
		t.Fatalf("sidecar in-flight gauge after drain = %v, want 0", got)
	}
	if got := workerMetricValue(t, reg, "idekube_worker_ask_rejected_total", "sidecar"); got != 0 {
		t.Fatalf("sidecar rejected counter = %v, want 0", got)
	}

	close(bgRelease)
	bgWG.Wait()
	if got := workerMetricValue(t, reg, "idekube_worker_ask_in_flight", "bg"); got != 0 {
		t.Fatalf("bg in-flight gauge after drain = %v, want 0", got)
	}
}

func TestMeterReportPlumbingBodyFrameOfAndServe(t *testing.T) {
	report := &workerv1.MeterReport{
		At:       123456,
		Boot:     "boot-1",
		Sequence: 42,
		Last:     true,
		Workspaces: []*workerv1.WorkspaceMeter{{
			Id:                  "ws-1",
			PodUid:              "pod-uid-1",
			NetworkRxBytesTotal: 100,
			NetworkTxBytesTotal: 200,
			CpuUsageMsTotal:     300,
		}},
	}
	frame, err := frameOf(report)
	if err != nil {
		t.Fatalf("frameOf(MeterReport): %v", err)
	}
	if frame.GetMeterReport() != report {
		t.Fatalf("frameOf did not attach MeterReport: %v", frame)
	}
	if got := body(frame); got != report {
		t.Fatalf("body(frame) = %T, want MeterReport", got)
	}

	w := &Workers{
		handlers: map[protoreflect.FullName]handler{},
		bgAsking: make(chan struct{}, 2),
	}
	var received *workerv1.MeterReport
	Serve(w, func(_ context.Context, _ uuid.UUID, m *workerv1.MeterReport) (proto.Message, error) {
		received = m
		return nil, nil
	})
	s := &session{workers: w, worker: uuid.New(), greeted: true}
	reply, err := s.handle(t.Context(), frame)
	if err != nil {
		t.Fatalf("handle(MeterReport): %v", err)
	}
	if reply == nil || received == nil || received.Sequence != 42 {
		t.Fatalf("received = %+v, reply = %v", received, reply)
	}
}

func TestTellChDebounceCoalescesBursts(t *testing.T) {
	w := &Workers{
		tellQuiet: 30 * time.Millisecond,
		tellMax:   120 * time.Millisecond,
	}
	s := &session{
		workers: w,
		greeted: true,
		check:   make(chan struct{}, 1),
		tellNow: make(chan struct{}, 1),
		tellCh:  make(chan struct{}, 1),
	}
	done := make(chan struct{})
	var tellCalls atomic.Int32
	var beatCalls atomic.Int32
	beatDone := make(chan struct{}, 1)
	tellDone := make(chan struct{}, 10)

	var wg sync.WaitGroup
	wg.Go(func() {
		s.watchLoop(done, nil, nil,
			func(context.Context) error {
				beatCalls.Add(1)
				select {
				case beatDone <- struct{}{}:
				default:
				}
				return nil
			},
			func(context.Context) error {
				tellCalls.Add(1)
				select {
				case tellDone <- struct{}{}:
				default:
				}
				return nil
			},
		)
	})
	defer func() {
		close(done)
		wg.Wait()
	}()

	// Initial connect tell (tellNow) fires immediately without debounce delay.
	s.tellNow <- struct{}{}
	select {
	case <-tellDone:
	case <-time.After(time.Second):
		t.Fatal("initial tellNow did not fire immediately")
	}
	tellCalls.Store(0)

	// Burst 1: 15 nudges inside 10ms must coalesce into exactly 1 tell after quietWindow.
	for range 15 {
		select {
		case s.tellCh <- struct{}{}:
		default:
		}
		time.Sleep(time.Millisecond)
	}
	// Check beat remains responsive while tellCh is coalescing.
	s.check <- struct{}{}
	select {
	case <-beatDone:
	case <-time.After(time.Second):
		t.Fatal("beat stalled while tellCh was coalescing")
	}
	select {
	case <-tellDone:
	case <-time.After(time.Second):
		t.Fatal("debounced tell did not fire after quiet window")
	}
	time.Sleep(50 * time.Millisecond)
	if got := tellCalls.Load(); got != 1 {
		t.Fatalf("burst 1 tell calls = %d, want 1", got)
	}

	// Burst 2: continuous nudges every 10ms for 260ms must flush via maxWindow (<= 4 calls, not 26).
	tellCalls.Store(0)
	stopBurst := time.Now().Add(260 * time.Millisecond)
	for time.Now().Before(stopBurst) {
		select {
		case s.tellCh <- struct{}{}:
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	if got := tellCalls.Load(); got < 2 || got > 5 {
		t.Fatalf("sustained burst tell calls = %d, want 2..5 (bounded by maxWindow)", got)
	}
}

func TestPlacementLoadCacheCommitDeltaAndLiveFallback(t *testing.T) {
	workerID := uuid.New()
	var loadCalls, loadOneCalls atomic.Int32
	liveLoad := Load{Devices: map[string]int64{"t4": 1}}
	liveLoad.AddPods(1000, 1024, 1)

	w := &Workers{}
	w.Resource(Resource{
		Kind: worker.Workspace,
		Load: func(context.Context, db.DBTX) (map[uuid.UUID]Load, error) {
			loadCalls.Add(1)
			return map[uuid.UUID]Load{workerID: cloneLoad(liveLoad)}, nil
		},
		LoadOne: func(context.Context, db.DBTX, uuid.UUID) (Load, error) {
			loadOneCalls.Add(1)
			return cloneLoad(liveLoad), nil
		},
	})
	w.Resource(Resource{
		Kind: worker.Volume,
		Load: func(context.Context, db.DBTX) (map[uuid.UUID]Load, error) {
			return map[uuid.UUID]Load{workerID: {Count: 10}}, nil
		},
	})

	// First placementLoadOf misses and loads once; subsequent calls hit cache.
	got1, cached1, err := w.placementLoadOf(t.Context(), nil, worker.Workspace, workerID)
	if err != nil || cached1 || got1.CPUm != 1000 {
		t.Fatalf("first placementLoadOf = (%+v, cached=%v, err=%v)", got1, cached1, err)
	}
	got2, cached2, err := w.placementLoadOf(t.Context(), nil, worker.Workspace, workerID)
	if err != nil || !cached2 || got2.CPUm != 1000 {
		t.Fatalf("second placementLoadOf = (%+v, cached=%v, err=%v)", got2, cached2, err)
	}
	if loadOneCalls.Load() != 1 || loadCalls.Load() != 0 {
		t.Fatalf("calls = (loadOne=%d, load=%d), want (1, 0)", loadOneCalls.Load(), loadCalls.Load())
	}

	// Single-node placement delta updates cache immediately without re-querying DB.
	w.notePlaced(nil, workerID, Need{CPUm: 2000, MemoryMB: 2048, Accelerator: "t4", Devices: 1, Count: 1})
	got3, cached3, err := w.placementLoadOf(t.Context(), nil, worker.Workspace, workerID)
	if err != nil || !cached3 || got3.CPUm != 3000 || got3.MemoryMB != 3072 || got3.Devices["t4"] != 2 {
		t.Fatalf("after delta placementLoadOf = (%+v, cached=%v, err=%v)", got3, cached3, err)
	}
	if cpu, memory := requested(worker.DefaultConfig(), got3); cpu != 300 || memory != 768 {
		t.Fatalf("cached requests = %d / %d, want 300 / 768", cpu, memory)
	}
	if loadOneCalls.Load() != 1 {
		t.Fatalf("delta should not trigger DB reload: loadOne=%d", loadOneCalls.Load())
	}

	// Multi-node gang placement invalidates cache so next read refreshes exact DB state.
	liveLoad = Load{CPUm: 5000, MemoryMB: 8192, Devices: map[string]int64{"t4": 4}}
	w.notePlaced(nil, workerID, Need{CPUm: 1000, MemoryMB: 1024, Count: 4})
	got4, cached4, err := w.placementLoadOf(t.Context(), nil, worker.Workspace, workerID)
	if err != nil || cached4 || got4.CPUm != 5000 || got4.Devices["t4"] != 4 {
		t.Fatalf("after gang invalidation = (%+v, cached=%v, err=%v)", got4, cached4, err)
	}
	if loadOneCalls.Load() != 2 {
		t.Fatalf("expected 1 reload after gang invalidation: loadOne=%d", loadOneCalls.Load())
	}

	// Live refresh reflects freed capacity immediately.
	liveLoad = Load{CPUm: 0, MemoryMB: 0}
	fresh, err := w.refreshLoadOf(t.Context(), nil, worker.Workspace, workerID)
	if err != nil || fresh.CPUm != 0 {
		t.Fatalf("refreshLoadOf = (%+v, %v), want CPUm=0", fresh, err)
	}
}

func TestStaggerWorkspaceNudges(t *testing.T) {
	workerID := uuid.New()
	now := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	held := make([]Held, 61)
	for i := range 60 {
		held[i] = Held{Kind: worker.Workspace, ID: fmt.Sprintf("ws-%02d", i)}
	}
	held[60] = Held{Kind: worker.Workspace, ID: "ws-del", Deleting: true}

	type scheduled struct {
		count int
		at    time.Time
	}
	var batches []scheduled
	w := &Workers{}
	w.Resource(Resource{
		Kind: worker.Workspace,
		Rows: func(context.Context, db.DBTX, uuid.UUID) ([]Held, error) { return held, nil },
		NudgeAt: func(_ context.Context, _ db.DBTX, _ uuid.UUID, ids []string, at time.Time) error {
			batches = append(batches, scheduled{count: len(ids), at: at})
			return nil
		},
	})
	n, err := w.staggerWorkspaceNudges(t.Context(), nil, workerID, now)
	if err != nil {
		t.Fatal(err)
	}
	if n != 60 || len(batches) != 3 {
		t.Fatalf("nudged=%d batches=%+v, want 60 across 3 batches", n, batches)
	}
	wantCounts := []int{25, 25, 10}
	for i, want := range wantCounts {
		wantAt := now.Add(time.Duration(i) * caRotateBatchDelay)
		if batches[i].count != want || !batches[i].at.Equal(wantAt) {
			t.Fatalf("batch %d = %+v, want count=%d at=%v", i, batches[i], want, wantAt)
		}
	}
}

func TestSettingsReloadNudgesSessionsWithoutFlushingPKI(t *testing.T) {
	workerID := uuid.New()
	s := &session{check: make(chan struct{}, 1)}
	w := &Workers{
		sessions:   map[*session]struct{}{s: {}},
		stateCache: store.StateRow{InstallationID: uuid.New(), Epoch: 7},
		stateAt:    time.Now(),
		caCache: map[uuid.UUID]cachedCA{
			workerID: {caCert: "ca-pem", fetchedAt: time.Now()},
		},
		sidecarCache: map[sidecarCacheKey]cachedSidecarCert{
			{worker: workerID, workspace: "ws-1"}: {caBundle: "ca-pem"},
		},
	}

	// Unrelated settings changes must neither wake sessions nor flush state/PKI caches.
	w.settingsReloaded(t.Context(), []string{"auth", "billing"})
	select {
	case <-s.check:
		t.Fatal("unrelated settings change unexpectedly woke session")
	default:
	}
	if w.stateAt.IsZero() || len(w.caCache) != 1 || len(w.sidecarCache) != 1 {
		t.Fatalf("unrelated settings change flushed caches: stateZero=%v ca=%d sidecar=%d",
			w.stateAt.IsZero(), len(w.caCache), len(w.sidecarCache))
	}

	// worker and platform settings changes wake sessions WITHOUT flushing state or PKI caches.
	for _, sec := range []string{Defaults.Name(), platform.Section.Name()} {
		w.settingsReloaded(t.Context(), []string{"other", sec})
		select {
		case <-s.check:
		default:
			t.Fatalf("section %q change did not wake session", sec)
		}
		if w.stateAt.IsZero() || len(w.caCache) != 1 || len(w.sidecarCache) != 1 {
			t.Fatalf("section %q change unexpectedly flushed state/PKI caches: stateZero=%v ca=%d sidecar=%d",
				sec, w.stateAt.IsZero(), len(w.caCache), len(w.sidecarCache))
		}
	}

	// Explicit worker bus recheck still flushes state and PKI caches and wakes sessions.
	if err := w.recheck(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.check:
	default:
		t.Fatal("recheck did not wake session")
	}
	if !w.stateAt.IsZero() || len(w.caCache) != 0 || len(w.sidecarCache) != 0 {
		t.Fatalf("recheck did not flush caches: stateZero=%v ca=%d sidecar=%d",
			w.stateAt.IsZero(), len(w.caCache), len(w.sidecarCache))
	}
}

func TestCanReconnectRecoverRespectsRestoreFence(t *testing.T) {
	r0, r1 := uuid.New(), uuid.New()
	state := store.StateRow{Epoch: 100, RestoreID: r1}

	cases := []struct {
		name           string
		row            store.Worker
		agentEpoch     int64
		agentMaint     string
		agentRestoreID string
		want           bool
	}{
		{
			name:           "worker in maintenance never auto-recovers",
			row:            store.Worker{State: "maintenance", ResumedRestoreID: &r1},
			agentRestoreID: r0.String(),
			want:           false,
		},
		{
			name:           "pre-restore resume cannot auto-recover restore fence mismatch",
			row:            store.Worker{State: "active", ResumedRestoreID: &r0},
			agentMaint:     "the control plane's database was restored",
			agentRestoreID: r0.String(),
			want:           false,
		},
		{
			name:           "nil resumed_restore_id cannot auto-recover restore fence mismatch",
			row:            store.Worker{State: "active"},
			agentMaint:     "the control plane's database was restored",
			agentRestoreID: r0.String(),
			want:           false,
		},
		{
			name:           "post-restore resume recovers reconnecting agent holding old restore_id",
			row:            store.Worker{State: "active", ResumedRestoreID: &r1},
			agentMaint:     "the control plane's database was restored",
			agentRestoreID: r0.String(),
			want:           true,
		},
		{
			name:           "epoch rollback still waits for epoch to advance past agent",
			row:            store.Worker{State: "active", ResumedRestoreID: &r1},
			agentEpoch:     100,
			agentRestoreID: r0.String(),
			want:           false,
		},
		{
			name:           "manual maintenance recovers once worker resumed",
			row:            store.Worker{State: "active", ResumedRestoreID: &r1},
			agentMaint:     worker.ManualMaintenance,
			agentRestoreID: r1.String(),
			want:           true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resumedAt := time.Now().Add(-time.Minute)
			row := tc.row
			row.ResumedAt = &resumedAt
			reason := tc.agentMaint
			if reason == "" {
				reason = "held"
			}
			hold := classifyMaintenanceHold(reason, tc.agentEpoch, tc.agentRestoreID)
			if got := ShouldResume(row, state, hold, time.Now(), time.Time{}); got != tc.want {
				t.Fatalf("ShouldResume = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCompareExternalVolumesNeverOrphanOrAhead(t *testing.T) {
	seen := map[string]*workerv1.ObjectStatus{
		// External volume deleted from DB right before snapshot arrived.
		"ext-deleted": {
			Object: worker.Ref(worker.Volume, "ext-deleted"), Phase: workerv1.Phase_PHASE_READY, CapacityMb: 1024, External: true,
		},
		// External volume still known in DB, even with a bogus generation.
		"ext-known": {
			Object: worker.Ref(worker.Volume, "ext-known"), Generation: 99, Phase: workerv1.Phase_PHASE_READY, CapacityMb: 2048, External: true,
		},
		// Managed orphan volume must still be detected.
		"managed-orphan": {
			Object: worker.Ref(worker.Volume, "managed-orphan"), Generation: 1, Phase: workerv1.Phase_PHASE_READY,
		},
	}
	rows := []Row{
		{ID: "ext-known", Generation: 1, Phase: "ready", Kept: false},
		{ID: "ext-missing", Generation: 1, Phase: "ready", Kept: false},
	}
	compared := Compare(seen, rows, func(row Row, status *workerv1.ObjectStatus) bool {
		return status != nil && status.Phase == workerv1.Phase_PHASE_READY
	})
	if len(compared.Ahead) != 0 {
		t.Fatalf("external volume triggered Ahead: %v", compared.Ahead)
	}
	if len(compared.Lost) != 0 {
		t.Fatalf("external volume with Kept=false triggered Lost: %v", compared.Lost)
	}
	if len(compared.Stale) != 1 || compared.Stale[0] != "ext-missing" {
		t.Fatalf("Stale = %v, want [ext-missing]", compared.Stale)
	}
	if len(compared.Orphans) != 1 || compared.Orphans[0] != "managed-orphan" {
		t.Fatalf("Orphans = %v, want [managed-orphan] (external volume must never be orphaned)", compared.Orphans)
	}
}

type fakeNonThreadSafeTx struct {
	db.DBTX
	done bool
}

func (f *fakeNonThreadSafeTx) use() error {
	if f.done {
		return db.ErrFinished
	}
	f.done = false
	return nil
}

func (f *fakeNonThreadSafeTx) rollback() {
	f.done = true
}

func TestPlacementLoadNonDetachedCancelNoTxRace(t *testing.T) {
	workerID := uuid.New()

	t.Run("placementLoads", func(t *testing.T) {
		leaderTx := &fakeNonThreadSafeTx{}
		followerTx := &fakeNonThreadSafeTx{}
		leaderEntered := make(chan struct{})
		w := &Workers{}
		w.Resource(Resource{
			Kind: worker.Workspace,
			Load: func(ctx context.Context, q db.DBTX) (map[uuid.UUID]Load, error) {
				tx := q.(*fakeNonThreadSafeTx)
				if tx == leaderTx {
					close(leaderEntered)
					<-ctx.Done()
					time.Sleep(2 * time.Millisecond)
					_ = tx.use()
					return nil, ctx.Err()
				}
				if err := tx.use(); err != nil {
					return nil, err
				}
				return map[uuid.UUID]Load{workerID: {CPUm: 2000, MemoryMB: 4096}}, nil
			},
		})

		leaderCtx, cancelLeader := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		leaderErr := make(chan error, 1)
		wg.Go(func() {
			_, _, err := w.placementLoads(leaderCtx, leaderTx)
			// Mirrors api.Register's defer r.Tx.Rollback() immediately on return.
			leaderTx.rollback()
			leaderErr <- err
		})

		<-leaderEntered
		followerRes := make(chan Load, 1)
		followerErr := make(chan error, 1)
		wg.Go(func() {
			loads, _, err := w.placementLoads(t.Context(), followerTx)
			followerTx.rollback()
			if err != nil {
				followerErr <- err
				return
			}
			followerRes <- loads[worker.Workspace][workerID]
		})

		// Let the follower join the leader's in-flight singleflight call.
		time.Sleep(10 * time.Millisecond)
		cancelLeader()
		wg.Wait()

		if err := <-leaderErr; !errors.Is(err, context.Canceled) {
			t.Fatalf("leader err = %v, want context.Canceled", err)
		}
		select {
		case err := <-followerErr:
			t.Fatalf("follower err = %v, want retry success", err)
		case got := <-followerRes:
			if got.CPUm != 2000 || got.MemoryMB != 4096 {
				t.Fatalf("follower load = %+v, want CPUm=2000 MemoryMB=4096", got)
			}
		}
	})

	t.Run("placementLoadOf", func(t *testing.T) {
		leaderTx := &fakeNonThreadSafeTx{}
		followerTx := &fakeNonThreadSafeTx{}
		leaderEntered := make(chan struct{})
		w := &Workers{}
		w.Resource(Resource{
			Kind: worker.Workspace,
			LoadOne: func(ctx context.Context, q db.DBTX, _ uuid.UUID) (Load, error) {
				tx := q.(*fakeNonThreadSafeTx)
				if tx == leaderTx {
					close(leaderEntered)
					<-ctx.Done()
					time.Sleep(2 * time.Millisecond)
					_ = tx.use()
					return Load{}, ctx.Err()
				}
				if err := tx.use(); err != nil {
					return Load{}, err
				}
				return Load{CPUm: 3000, MemoryMB: 6144}, nil
			},
		})

		leaderCtx, cancelLeader := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		leaderErr := make(chan error, 1)
		wg.Go(func() {
			_, _, err := w.placementLoadOf(leaderCtx, leaderTx, worker.Workspace, workerID)
			leaderTx.rollback()
			leaderErr <- err
		})

		<-leaderEntered
		followerRes := make(chan Load, 1)
		followerErr := make(chan error, 1)
		wg.Go(func() {
			got, _, err := w.placementLoadOf(t.Context(), followerTx, worker.Workspace, workerID)
			followerTx.rollback()
			if err != nil {
				followerErr <- err
				return
			}
			followerRes <- got
		})

		time.Sleep(10 * time.Millisecond)
		cancelLeader()
		wg.Wait()

		if err := <-leaderErr; !errors.Is(err, context.Canceled) {
			t.Fatalf("leader err = %v, want context.Canceled", err)
		}
		select {
		case err := <-followerErr:
			t.Fatalf("follower err = %v, want retry success", err)
		case got := <-followerRes:
			if got.CPUm != 3000 || got.MemoryMB != 6144 {
				t.Fatalf("follower load = %+v, want CPUm=3000 MemoryMB=6144", got)
			}
		}
	})
}

func TestSidecarImageResolution(t *testing.T) {
	prev := config.Version
	t.Cleanup(func() { config.Version = prev })

	cases := []struct {
		name         string
		cpVersion    string
		named        string
		agentVersion string
		want         string
	}{
		{
			name:         "explicit setting wins",
			cpVersion:    "tmp-123",
			named:        "registry.internal/idekube/sidecar:v0.1.0",
			agentVersion: "v0.1.0",
			want:         "registry.internal/idekube/sidecar:v0.1.0",
		},
		{
			name:         "temporary control plane tag uses worker agent release",
			cpVersion:    "v0.1.0-2-g8f617d91",
			agentVersion: "v0.1.0",
			want:         "ghcr.io/idekube-project/idekube-platform-sidecar:v0.1.0",
		},
		{
			name:         "dev control plane uses worker agent release",
			cpVersion:    "dev",
			agentVersion: "v0.1.0",
			want:         "ghcr.io/idekube-project/idekube-platform-sidecar:v0.1.0",
		},
		{
			name:         "rolling upgrade keeps older worker on its own sidecar",
			cpVersion:    "v0.2.0",
			agentVersion: "v0.1.0",
			want:         "ghcr.io/idekube-project/idekube-platform-sidecar:v0.1.0",
		},
		{
			name:         "unknown agent version falls back to control plane release",
			cpVersion:    "v0.1.0",
			agentVersion: "",
			want:         "ghcr.io/idekube-project/idekube-platform-sidecar:v0.1.0",
		},
		{
			name:         "dev agent falls back to released control plane",
			cpVersion:    "v0.1.0",
			agentVersion: "dev",
			want:         "ghcr.io/idekube-project/idekube-platform-sidecar:v0.1.0",
		},
		{
			name:         "both dev falls back to dev",
			cpVersion:    "dev",
			agentVersion: "dev",
			want:         "ghcr.io/idekube-project/idekube-platform-sidecar:dev",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			config.Version = tc.cpVersion
			if got := SidecarImage(tc.named, tc.agentVersion); got != tc.want {
				t.Fatalf("SidecarImage(%q, %q) with cp=%q = %q, want %q",
					tc.named, tc.agentVersion, tc.cpVersion, got, tc.want)
			}
		})
	}
}
