package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/gateway"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
)

type scaleCluster struct {
	Cluster
	watched       atomic.Bool
	healthyErr    atomic.Pointer[error]
	healthyCalls  atomic.Int32
	features      []worker.Feature
	usage         *workerv1.Usage
	meters        []*workerv1.WorkspaceMeter
	usageCalls    atomic.Int32
	statuses      []*workerv1.ObjectStatus
	statusCalls   atomic.Int32
	lastApplyCtx  atomic.Pointer[trace.SpanContext]
	routines      []worker.Routine
	statusesTimes chan time.Time
}

func (c *scaleCluster) Routines() []worker.Routine                    { return c.routines }
func (c *scaleCluster) Kinds() []string                               { return []string{worker.Workspace, worker.Volume} }
func (c *scaleCluster) Features() []worker.Feature                    { return c.features }
func (c *scaleCluster) Configure(worker.Config)                       {}
func (c *scaleCluster) Identify(string)                               {}
func (c *scaleCluster) Routes() ([]gateway.Route, error)              { return nil, nil }
func (c *scaleCluster) Recall(context.Context) (worker.Memory, error) { return worker.Memory{}, nil }
func (c *scaleCluster) Remember(context.Context, worker.Memory) error { return nil }
func (c *scaleCluster) Strangers(context.Context) (map[string]uint32, error) {
	return nil, nil
}
func (c *scaleCluster) Inventory(context.Context) (*workerv1.Inventory, error) {
	return &workerv1.Inventory{}, nil
}
func (c *scaleCluster) Watched() bool { return c.watched.Load() }
func (c *scaleCluster) Healthy(context.Context) error {
	c.healthyCalls.Add(1)
	if p := c.healthyErr.Load(); p != nil {
		return *p
	}
	return nil
}
func (c *scaleCluster) Statuses() ([]*workerv1.ObjectStatus, error) {
	c.statusCalls.Add(1)
	if c.statusesTimes != nil {
		select {
		case c.statusesTimes <- time.Now():
		default:
		}
	}
	return c.statuses, nil
}
func (c *scaleCluster) UsageAndMeter(context.Context) (*workerv1.Usage, []*workerv1.WorkspaceMeter, error) {
	c.usageCalls.Add(1)
	return c.usage, c.meters, nil
}
func (c *scaleCluster) Apply(ctx context.Context, _ *workerv1.Apply) (*workerv1.Observation, error) {
	sc := trace.SpanContextFromContext(ctx)
	c.lastApplyCtx.Store(&sc)
	return worker.Seen(workerv1.Phase_PHASE_READY, ""), nil
}

func TestOpsPlaneProbesAndOptInPprof(t *testing.T) {
	t.Parallel()
	cluster := &scaleCluster{}
	a := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})

	mainH, opsH := a.HTTPHandlers(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("metrics"))
	}), true)

	// Legacy /healthz stays isolated from ops handler (404 on ops, 200 on main).
	rec := httptest.NewRecorder()
	opsH.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("ops /healthz = %d, want 404", rec.Code)
	}

	// /healthz/liveness is always 200 without external I/O.
	rec = httptest.NewRecorder()
	opsH.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz/liveness", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("ops /healthz/liveness = %d, want 200", rec.Code)
	}

	// /healthz/startup returns 503 until informers sync, then 200.
	rec = httptest.NewRecorder()
	opsH.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz/startup", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ops /healthz/startup before sync = %d, want 503", rec.Code)
	}
	cluster.watched.Store(true)
	rec = httptest.NewRecorder()
	opsH.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz/startup", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("ops /healthz/startup after sync = %d, want 200", rec.Code)
	}

	// /healthz/readiness returns 503 before initial link, then 200 once linked + watched.
	rec = httptest.NewRecorder()
	opsH.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz/readiness", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ops /healthz/readiness before link = %d, want 503", rec.Code)
	}
	a.standing.link(true)
	rec = httptest.NewRecorder()
	opsH.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz/readiness", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("ops /healthz/readiness after link = %d, want 200", rec.Code)
	}

	// /healthz/dependencies caches for 5s and coalesces rapid scrapes.
	rec = httptest.NewRecorder()
	opsH.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz/dependencies", nil))
	if rec.Code != http.StatusServiceUnavailable {
		// a.conn is nil, so link dependency reports down -> degraded (503).
		t.Fatalf("ops /healthz/dependencies with nil conn = %d, want 503", rec.Code)
	}
	var report DependenciesReport
	if err := json.NewDecoder(rec.Body).Decode(&report); err != nil {
		t.Fatalf("decode dependencies JSON: %v", err)
	}
	if report.Status != "degraded" || report.Dependencies.Kubernetes.Status != "ok" || report.Dependencies.Link.Status != "down" || report.Dependencies.Gateway.Status != "disabled" {
		t.Fatalf("unexpected dependencies report: %+v", report)
	}
	for range 4 {
		r := httptest.NewRecorder()
		opsH.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/healthz/dependencies", nil))
	}
	if got := cluster.healthyCalls.Load(); got != 1 {
		t.Fatalf("Cluster.Healthy called %d times within 5s TTL, want 1", got)
	}

	// /debug/pprof/ is disabled (404) by default.
	rec = httptest.NewRecorder()
	opsH.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("ops /debug/pprof/ with PprofEnabled=false = %d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	mainH.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("main /debug/pprof/ = %d, want 404", rec.Code)
	}

	// When opted in via PprofEnabled=true, /debug/pprof/ is served ONLY on opsHandler.
	a.PprofEnabled = true
	mainH2, opsH2 := a.HTTPHandlers(nil, true)
	rec = httptest.NewRecorder()
	opsH2.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("ops /debug/pprof/ with PprofEnabled=true = %d, want 200", rec.Code)
	}
	rec = httptest.NewRecorder()
	mainH2.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("main /debug/pprof/ with separateMetrics must remain 404, got %d", rec.Code)
	}
}

func TestFrameRevisionsWakesOnlySidecarsNotGateway(t *testing.T) {
	t.Parallel()
	cluster := &scaleCluster{
		routines: []worker.Routine{{Name: "test-routine", Do: func(context.Context) error { return nil }}},
	}
	a := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
	ready := make(chan struct{})
	close(ready)

	frame := &workerv1.Frame{Body: &workerv1.Frame_Revisions{Revisions: &workerv1.Revisions{
		Workspaces: map[string]int64{"ws-1": 42},
	}}}
	if _, err := a.answer(t.Context(), ready, frame); err != nil {
		t.Fatalf("answer(Frame_Revisions): %v", err)
	}

	select {
	case <-a.residecar:
	default:
		t.Fatal("Frame_Revisions did not wake residecar")
	}
	select {
	case <-a.reroute:
		t.Fatal("Frame_Revisions unexpectedly woke gateway reroute")
	default:
	}
	select {
	case <-a.routines[0].wake:
		t.Fatal("Frame_Revisions unexpectedly woke background routine")
	default:
	}
}

func TestFollowerConnectSnapshotStaggersAndWakesOnLeadership(t *testing.T) {
	t.Parallel()
	aSingle := New(Options{Cluster: &scaleCluster{}, Log: slog.New(slog.DiscardHandler)})
	if d := aSingle.followerSnapshotDelay(); d != 0 {
		t.Fatalf("single-agent delay without Peers = %v, want 0", d)
	}
	aMulti := New(Options{Cluster: &scaleCluster{}, Peers: "agents:9091", Log: slog.New(slog.DiscardHandler)})
	for range 20 {
		d := aMulti.followerSnapshotDelay()
		if d < defaultFollowerSnapshotMin || d >= defaultFollowerSnapshotMax {
			t.Fatalf("followerSnapshotDelay = %v, want in [%v, %v)", d, defaultFollowerSnapshotMin, defaultFollowerSnapshotMax)
		}
	}

	// End-to-end session test: follower delays snapshot by configured stagger window,
	// whereas gaining leadership cancels the stagger immediately.
	runSession := func(promoteEarly bool) time.Duration {
		t.Helper()
		cluster := &scaleCluster{statusesTimes: make(chan time.Time, 1)}
		var helloAt atomic.Int64
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			conn := link.New(r.Context(), ws, func(_ context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
				switch in.Body.(type) {
				case *workerv1.Frame_Hello:
					helloAt.Store(time.Now().UnixNano())
					return &workerv1.Frame{Body: &workerv1.Frame_Configure{Configure: &workerv1.Configure{
						Worker: "w1", WorkerId: "wid-1", Installation: "inst-1", Config: []byte(`{}`),
					}}}, nil
				case *workerv1.Frame_Statuses:
					return &workerv1.Frame{Body: &workerv1.Frame_Orphans{Orphans: &workerv1.Orphans{}}}, nil
				default:
					return nil, nil
				}
			}, nil, slog.New(slog.DiscardHandler))
			_ = conn.Run()
		}))
		defer srv.Close()

		a := New(Options{
			URL: srv.URL, Insecure: true, Token: "tok", Cluster: cluster, HTTP: srv.Client(),
			Log: slog.New(slog.DiscardHandler),
		})
		a.followerSnapshotMin = 180 * time.Millisecond
		a.followerSnapshotMax = 220 * time.Millisecond

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = a.session(ctx)
		}()
		if promoteEarly {
			for helloAt.Load() == 0 {
				time.Sleep(5 * time.Millisecond)
			}
			a.leading.Store(true)
			select {
			case a.becameLeader <- struct{}{}:
			default:
			}
		}
		var snapAt time.Time
		select {
		case snapAt = <-cluster.statusesTimes:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for connect snapshot")
		}
		cancel()
		<-done
		return snapAt.Sub(time.Unix(0, helloAt.Load()))
	}

	followerElapsed := runSession(false)
	if followerElapsed < 150*time.Millisecond {
		t.Fatalf("follower connect snapshot fired too quickly (%v), expected stagger >= 150ms", followerElapsed)
	}
	promotedElapsed := runSession(true)
	if promotedElapsed >= 150*time.Millisecond {
		t.Fatalf("promoted leader connect snapshot waited %v instead of waking immediately", promotedElapsed)
	}
}

func TestSendUsageEmitsMeterReportAndPreservesStorageClasses(t *testing.T) {
	t.Parallel()
	// Verify usagePages preserves StorageClasses across pages without duplication.
	u := &workerv1.Usage{
		At: 1700000000, WindowS: 60,
		Workspaces: []*workerv1.WorkspaceUsage{{Id: "w1"}, {Id: "w2"}, {Id: "w3"}},
		StorageClasses: []*workerv1.StorageClassUsage{
			{StorageClass: "cephfs", Shared: true, PhysicalUsedMb: 100, PhysicalCapacityMb: 1000},
		},
	}
	pages := usagePages(u, 2)
	if len(pages) != 2 || !pages[1].Last || pages[0].Last {
		t.Fatalf("unexpected usage pages: %+v", pages)
	}
	if len(pages[0].StorageClasses) != 1 || len(pages[1].StorageClasses) != 0 {
		t.Fatalf("StorageClasses should appear once across pages, got p0=%d p1=%d", len(pages[0].StorageClasses), len(pages[1].StorageClasses))
	}

	// Verify sendUsage emits both Frame_Usage and paged Frame_MeterReport with monotonic sequences.
	var mu sync.Mutex
	var gotUsage []*workerv1.Usage
	var gotMeters []*workerv1.MeterReport
	received := make(chan struct{}, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		conn := link.New(r.Context(), ws, func(_ context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
			mu.Lock()
			switch b := in.Body.(type) {
			case *workerv1.Frame_Usage:
				gotUsage = append(gotUsage, b.Usage)
			case *workerv1.Frame_MeterReport:
				gotMeters = append(gotMeters, b.MeterReport)
			}
			mu.Unlock()
			received <- struct{}{}
			return nil, nil
		}, nil, slog.New(slog.DiscardHandler))
		_ = conn.Run()
	}))
	defer srv.Close()

	ws, _, err := websocket.Dial(t.Context(), srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	clientConn := link.New(t.Context(), ws, nil, nil, slog.New(slog.DiscardHandler))
	go func() { _ = clientConn.Run() }()
	defer clientConn.Close(websocket.StatusNormalClosure, "")

	cluster := &scaleCluster{
		features: []worker.Feature{worker.Usage, worker.Meter},
		usage:    u,
		meters: []*workerv1.WorkspaceMeter{
			{Id: "w1", PodUid: "pod-1", NetworkRxBytesTotal: 100, NetworkTxBytesTotal: 200, CpuUsageMsTotal: 3000},
			{Id: "w2", PodUid: "pod-2", NetworkRxBytesTotal: 400, NetworkTxBytesTotal: 500, CpuUsageMsTotal: 6000},
		},
	}
	a := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
	a.leading.Store(true)

	a.sendUsage(t.Context(), clientConn)
	a.sendUsage(t.Context(), clientConn)

	// Expect 2 sends * (1 usage frame + 1 meter frame) = 4 frames.
	for range 4 {
		select {
		case <-received:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for usage and meter frames")
		}
	}
	if cluster.usageCalls.Load() != 2 {
		t.Fatalf("UsageAndMeter called %d times, want 2", cluster.usageCalls.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(gotUsage) != 2 || len(gotMeters) != 2 {
		t.Fatalf("got %d usage and %d meter frames, want 2 and 2", len(gotUsage), len(gotMeters))
	}
	if gotMeters[0].Boot != a.boot || gotMeters[0].Sequence != 1 || !gotMeters[0].Last || len(gotMeters[0].Workspaces) != 2 {
		t.Fatalf("unexpected first MeterReport: %+v", gotMeters[0])
	}
	if gotMeters[1].Sequence != 2 || !gotMeters[1].Last {
		t.Fatalf("unexpected second MeterReport sequence: %+v", gotMeters[1])
	}
}

func TestJournalRateLimitsAndDeduplicatesErrorStorm(t *testing.T) {
	t.Parallel()
	j := NewJournal(slog.DiscardHandler)
	base := time.Unix(1700000000, 0)

	for i := range 1000 {
		rec := slog.NewRecord(base.Add(time.Duration(i)*time.Millisecond), slog.LevelError, "sidecar push failed", 0)
		rec.AddAttrs(slog.Int("attempt", i))
		if err := j.Handle(t.Context(), rec); err != nil {
			t.Fatal(err)
		}
	}
	batch1 := j.take()
	if batch1 == nil || len(batch1.Lines) != dedupBurst {
		t.Fatalf("got %d lines during storm, want dedupBurst=%d", len(batch1.GetLines()), dedupBurst)
	}
	if wantDropped := uint32(1000 - dedupBurst); batch1.Dropped != wantDropped {
		t.Fatalf("Dropped = %d, want %d", batch1.Dropped, wantDropped)
	}

	// Next window emits again and annotates the prior suppressed count.
	after := slog.NewRecord(base.Add(dedupWindow+time.Second), slog.LevelError, "sidecar push failed", 0)
	if err := j.Handle(t.Context(), after); err != nil {
		t.Fatal(err)
	}
	batch2 := j.take()
	if batch2 == nil || len(batch2.Lines) != 1 || !strings.Contains(batch2.Lines[0].Attributes, fmt.Sprintf("suppressed=%d", 1000-dedupBurst)) {
		t.Fatalf("expected suppressed summary after window reset, got %+v", batch2)
	}

	// Distinct keys remain bounded to dedupMaxKeys.
	for i := range dedupMaxKeys + 100 {
		rec := slog.NewRecord(base.Add(2*dedupWindow+time.Duration(i)*time.Millisecond), slog.LevelWarn, fmt.Sprintf("unique-msg-%d", i), 0)
		_ = j.Handle(t.Context(), rec)
	}
	j.mu.Lock()
	keyCount := len(j.seen)
	j.mu.Unlock()
	if keyCount > dedupMaxKeys {
		t.Fatalf("journal dedup map exceeded cap: %d > %d", keyCount, dedupMaxKeys)
	}
}

func TestAnswerExtractsTraceparentIntoCommandContext(t *testing.T) {
	prev := otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.TraceContext{})
	defer otel.SetTextMapPropagator(prev)

	cluster := &scaleCluster{}
	a := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
	ready := make(chan struct{})
	close(ready)

	const (
		traceIDHex = "4bf92f3577b34da6a3ce929d0e0e4736"
		spanIDHex  = "00f067aa0ba902b7"
	)
	frame := &workerv1.Frame{
		Traceparent: "00-" + traceIDHex + "-" + spanIDHex + "-01",
		Body: &workerv1.Frame_Command{Command: &workerv1.Command{
			Body: &workerv1.Command_Apply{Apply: &workerv1.Apply{
				Spec: &workerv1.Apply_Workspace{Workspace: &workerv1.WorkspaceSpec{Id: "ws-trace"}},
			}},
		}},
	}
	if _, err := a.answer(t.Context(), ready, frame); err != nil {
		t.Fatalf("answer(Frame_Command): %v", err)
	}
	got := cluster.lastApplyCtx.Load()
	if got == nil || !got.IsValid() || got.TraceID().String() != traceIDHex || got.SpanID().String() != spanIDHex {
		t.Fatalf("extracted span context = %+v, want trace=%s span=%s", got, traceIDHex, spanIDHex)
	}
}

func TestDependenciesReportsKubernetesError(t *testing.T) {
	t.Parallel()
	cluster := &scaleCluster{}
	boom := errors.New("apiserver timeout")
	cluster.healthyErr.Store(&boom)
	a := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
	report := a.Dependencies(t.Context())
	if report.Status != "degraded" || report.Dependencies.Kubernetes.Status != "down" || report.Dependencies.Kubernetes.Error != "apiserver timeout" {
		t.Fatalf("unexpected degraded kubernetes report: %+v", report)
	}
}
