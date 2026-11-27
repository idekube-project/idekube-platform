package backup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/objectstore"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/backup/store"
)

type fakeRunStore struct {
	mu                sync.Mutex
	nextID            int64
	runs              []store.BackupRun
	lastScheduledTime time.Time
	now               func() time.Time

	startCalls         int
	setRunNameCalls    int
	finishDoneCalls    int
	finishFailedCalls  int
	finishCtxErr       error
	finishHasDeadline  bool
	lastFinish         store.FinishRunParams
	pruneEnqueuedCount int
	listDoneCalls      int
	pruneOldCalls      int
}

func (f *fakeRunStore) abandoned(context.Context) error { return nil }

func (f *fakeRunStore) setRunName(_ context.Context, id int64, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setRunNameCalls++
	for i := range f.runs {
		if f.runs[i].ID == id {
			f.runs[i].Name = name
		}
	}
	return nil
}

func (f *fakeRunStore) listActiveNames(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.runs {
		if (r.Status == "running" || r.Status == "done") && r.Name != "" {
			out = append(out, r.Name)
		}
	}
	return out, nil
}

func (f *fakeRunStore) listOrphanCandidateNames(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.runs {
		if (r.Status == "failed" || r.Status == "pruned") && r.Name != "" {
			out = append(out, r.Name)
		}
	}
	return out, nil
}

func (f *fakeRunStore) pruneOldRuns(_ context.Context, _ int32) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pruneOldCalls++
	return 0, nil
}

func (f *fakeRunStore) lastScheduled(context.Context) (time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	last := f.lastScheduledTime
	for _, r := range f.runs {
		if r.ActorName == "system" && r.StartedAt.After(last) {
			last = r.StartedAt
		}
	}
	return last, nil
}

func (f *fakeRunStore) startRun(_ context.Context, actor string) (store.BackupRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startCalls++
	f.nextID++
	ts := time.Now().UTC()
	if f.now != nil {
		ts = f.now().UTC()
	}
	run := store.BackupRun{
		ID:        f.nextID,
		Status:    "running",
		StartedAt: ts,
		ActorName: actor,
	}
	f.runs = append(f.runs, run)
	return run, nil
}

func (f *fakeRunStore) finishDone(ctx context.Context, arg store.FinishRunParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finishDoneCalls++
	f.finishCtxErr = ctx.Err()
	_, f.finishHasDeadline = ctx.Deadline()
	f.lastFinish = arg
	if err := ctx.Err(); err != nil {
		return err
	}
	for i := range f.runs {
		if f.runs[i].ID == arg.ID {
			f.runs[i].Status = arg.Status
			f.runs[i].Name = arg.Name
			f.runs[i].Bytes = arg.Bytes
			f.runs[i].Tables = arg.Tables
			f.runs[i].Error = arg.Error
		}
	}
	f.pruneEnqueuedCount++
	return nil
}

func (f *fakeRunStore) finishFailed(ctx context.Context, arg store.FinishRunParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finishFailedCalls++
	f.finishCtxErr = ctx.Err()
	_, f.finishHasDeadline = ctx.Deadline()
	f.lastFinish = arg
	if err := ctx.Err(); err != nil {
		return err
	}
	for i := range f.runs {
		if f.runs[i].ID == arg.ID {
			f.runs[i].Status = arg.Status
			f.runs[i].Name = arg.Name
			f.runs[i].Error = arg.Error
		}
	}
	return nil
}

func (f *fakeRunStore) listDone(context.Context) ([]store.BackupRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listDoneCalls++
	var done []store.BackupRun
	for _, run := range slices.Backward(f.runs) {
		if run.Status == "done" {
			done = append(done, run)
		}
	}
	return done, nil
}

func (f *fakeRunStore) pruned(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.runs {
		if f.runs[i].ID == id {
			f.runs[i].Status = "pruned"
		}
	}
	return nil
}

func newSettings(t *testing.T, oss objectstore.Settings, bcfg Settings) *settings.Store {
	t.Helper()
	st := settings.NewStore(nil, "")
	if err := st.Register(settings.New(objectstore.Section.Name(), objectstore.Section.Title(), func() objectstore.Settings { return oss })); err != nil {
		t.Fatal(err)
	}
	if err := st.Register(settings.New(Section.Name(), Section.Title(), func() Settings { return bcfg })); err != nil {
		t.Fatal(err)
	}
	return st
}

func newTestBackups(t *testing.T, oss objectstore.Settings, bcfg Settings, runs *fakeRunStore) *Backups {
	t.Helper()
	st := newSettings(t, oss, bcfg)
	deps := &module.Deps{
		Settings: st,
		Objects:  objectstore.New(st),
	}
	b := newBackups(deps)
	b.runs = runs
	b.take = func(_ context.Context, w io.Writer) (Manifest, error) {
		_, err := io.WriteString(w, "snapshot-bytes")
		return Manifest{Format: Format, Tables: []string{"users", "teams"}}, err
	}
	return b
}

func tripBreaker(t *testing.T, objects *objectstore.Store) {
	t.Helper()
	for range 3 {
		_ = objects.Delete(t.Context(), "trip-probe")
	}
	if objects.Available() {
		t.Fatal("expected circuit breaker to be open")
	}
}

func TestFinishRunSucceedsAfterCancelledContext(t *testing.T) {
	var deleteCalls atomic.Int32
	blockPut := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			select {
			case <-blockPut:
			case <-r.Context().Done():
			}
			w.WriteHeader(http.StatusInternalServerError)
		case http.MethodDelete:
			deleteCalls.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(func() {
		close(blockPut)
		srv.Close()
	})

	oss := objectstore.Settings{
		Endpoint: srv.URL, Region: "us-east-1", Bucket: "idekube",
		AccessKey: "k", SecretKey: "s", PathStyle: true,
	}
	runs := &fakeRunStore{}
	b := newTestBackups(t, oss, Section.Defaults(), runs)

	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Millisecond)
	defer cancel()

	job := &jobs.Job{Kind: take, Payload: json.RawMessage(`{"by":"admin"}`)}
	err := b.scheduled(ctx, job)
	if err == nil {
		t.Fatal("expected backup.take to fail when Put times out")
	}
	if ctx.Err() == nil {
		t.Fatal("expected caller ctx to be cancelled/expired")
	}
	if runs.finishFailedCalls != 1 {
		t.Fatalf("finishFailedCalls = %d, want 1", runs.finishFailedCalls)
	}
	if runs.finishCtxErr != nil || !runs.finishHasDeadline {
		t.Fatalf("FinishRun received invalid cleanup ctx: err=%v hasDeadline=%v", runs.finishCtxErr, runs.finishHasDeadline)
	}
	if runs.runs[0].Status != "failed" || runs.runs[0].Name != "" {
		t.Fatalf("run left in bad state: %+v", runs.runs[0])
	}
	if deleteCalls.Load() != 1 {
		t.Fatalf("expected 1 cleanup delete when OSS is still available, got %d", deleteCalls.Load())
	}
}

func TestCleanupDeleteSkippedWhenOSSCircuitOpen(t *testing.T) {
	var deleteCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deleteCalls.Add(1)
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	oss := objectstore.Settings{
		Endpoint: srv.URL, Region: "us-east-1", Bucket: "idekube",
		AccessKey: "k", SecretKey: "s", PathStyle: true,
	}
	runs := &fakeRunStore{}
	b := newTestBackups(t, oss, Section.Defaults(), runs)

	_ = b.d.Objects.Delete(t.Context(), "fail-1")
	_ = b.d.Objects.Delete(t.Context(), "fail-2")
	before := deleteCalls.Load()

	job := &jobs.Job{Kind: take, Payload: json.RawMessage(`{"by":"admin"}`)}
	err := b.scheduled(t.Context(), job)
	if err == nil {
		t.Fatal("expected error")
	}
	if b.d.Objects.Available() {
		t.Fatal("expected circuit breaker to be open after 3rd failure")
	}
	if runs.finishFailedCalls != 1 || runs.runs[0].Status != "failed" {
		t.Fatalf("expected run marked failed, got calls=%d run=%+v", runs.finishFailedCalls, runs.runs[0])
	}
	if deleteCalls.Load() != before {
		t.Fatalf("expected cleanup Delete to be skipped when circuit is open, got %d deletes", deleteCalls.Load()-before)
	}
}

func TestSeparatePruneJobDoesNotRerunTake(t *testing.T) {
	backend := s3mem.New()
	if err := backend.CreateBucket("idekube"); err != nil {
		t.Fatal(err)
	}
	fakes3 := gofakes3.New(backend).Server()
	var failDelete atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && failDelete.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		fakes3.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	oss := objectstore.Settings{
		Endpoint: srv.URL, Region: "us-east-1", Bucket: "idekube",
		AccessKey: "k", SecretKey: "s", PathStyle: true,
	}
	runs := &fakeRunStore{}
	b := newTestBackups(t, oss, Settings{
		SchedulePreset: "daily", Timezone: "UTC", Retention: Retention{KeepLast: 1},
	}, runs)

	var takeCount int
	b.take = func(_ context.Context, w io.Writer) (Manifest, error) {
		takeCount++
		_, err := io.WriteString(w, "snapshot-bytes")
		return Manifest{Format: Format, Tables: []string{"users"}}, err
	}

	failDelete.Store(true)
	for range 2 {
		job := &jobs.Job{Kind: take, Payload: json.RawMessage(`{"by":"admin"}`)}
		if err := b.scheduled(t.Context(), job); err != nil {
			t.Fatalf("backup.take failed: %v", err)
		}
	}
	if takeCount != 2 || runs.finishDoneCalls != 2 || runs.pruneEnqueuedCount != 2 {
		t.Fatalf("takeCount=%d finishDone=%d pruneEnqueued=%d", takeCount, runs.finishDoneCalls, runs.pruneEnqueuedCount)
	}
	if runs.listDoneCalls != 0 {
		t.Fatalf("backup.take must not run prune inline, listDoneCalls=%d", runs.listDoneCalls)
	}

	pruneJob := &jobs.Job{Kind: prune}
	err := b.pruneJob(t.Context(), pruneJob)
	apiErr, ok := errors.AsType[*apierr.Error](err)
	if !ok || apiErr.Status != http.StatusBadGateway || apiErr.Code != "object_storage_unreachable" {
		t.Fatalf("pruneJob on 500: got %v, want 502 object_storage_unreachable", err)
	}
	if takeCount != 2 {
		t.Fatalf("takeCount changed during prune failure: %d", takeCount)
	}

	failDelete.Store(false)
	pruneJob = &jobs.Job{Kind: prune}
	if err := b.pruneJob(t.Context(), pruneJob); err != nil {
		t.Fatalf("pruneJob retry failed: %v", err)
	}
	if runs.runs[0].Status != "pruned" || runs.runs[1].Status != "done" {
		t.Fatalf("unexpected run statuses: %+v", runs.runs)
	}
	if takeCount != 2 {
		t.Fatalf("takeCount changed on prune retry: %d", takeCount)
	}
	if res, ok := pruneJob.Result.(map[string]int); !ok || res["pruned"] != 1 {
		t.Fatalf("pruneJob result = %#v, want pruned=1", pruneJob.Result)
	}

	pruneJob = &jobs.Job{Kind: prune}
	if err := b.pruneJob(t.Context(), pruneJob); err != nil {
		t.Fatalf("second pruneJob failed: %v", err)
	}
	if res, ok := pruneJob.Result.(map[string]int); !ok || res["pruned"] != 0 {
		t.Fatalf("idempotent pruneJob result = %#v, want pruned=0", pruneJob.Result)
	}
}

func TestFailFastOnDegradedOSS(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	oss := objectstore.Settings{
		Endpoint: srv.URL, Region: "us-east-1", Bucket: "idekube",
		AccessKey: "k", SecretKey: "s", PathStyle: true,
	}
	runs := &fakeRunStore{}
	b := newTestBackups(t, oss, Settings{
		SchedulePreset: "daily", Timezone: "UTC", Retention: Retention{KeepLast: 1},
	}, runs)
	tripBreaker(t, b.d.Objects)

	schedJob := &jobs.Job{Kind: take}
	if err := b.scheduled(t.Context(), schedJob); err != nil {
		t.Fatalf("scheduled backup.take with open circuit returned error: %v", err)
	}
	if runs.startCalls != 0 {
		t.Fatalf("expected 0 StartRun calls when OSS is degraded, got %d", runs.startCalls)
	}
	res, ok := schedJob.Result.(map[string]string)
	if !ok || res["skipped"] == "" {
		t.Fatalf("expected skipped result, got %#v", schedJob.Result)
	}

	manualJob := &jobs.Job{Kind: take, Payload: json.RawMessage(`{"by":"admin"}`)}
	err := b.scheduled(t.Context(), manualJob)
	if apiErr, ok := errors.AsType[*apierr.Error](err); !ok || apiErr.Status != http.StatusBadGateway || apiErr.Code != "object_storage_unreachable" || apiErr.RetryAfter != 30 {
		t.Fatalf("manual backup.take with open circuit: got %v", err)
	}
	if runs.startCalls != 0 {
		t.Fatalf("expected 0 StartRun calls on degraded manual take, got %d", runs.startCalls)
	}

	runs.runs = []store.BackupRun{
		{ID: 1, Name: "backups/1.zst", Status: "done", StartedAt: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)},
		{ID: 2, Name: "backups/2.zst", Status: "done", StartedAt: time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)},
	}
	err = b.pruneJob(t.Context(), &jobs.Job{Kind: prune})
	if apiErr, ok := errors.AsType[*apierr.Error](err); !ok || apiErr.Status != http.StatusBadGateway || apiErr.Code != "object_storage_unreachable" || apiErr.RetryAfter != 30 {
		t.Fatalf("pruneJob with open circuit: got %v", err)
	}

	a := api.New(nil, b.d.Settings, apierr.NewErrors(), "test")
	a.Authenticate(func(context.Context, db.DBTX, string) (*authz.Principal, error) {
		return authz.NewPrincipal(uuid.Nil, "admin", []string{authz.SuperAdmin}, nil), nil
	})
	b.routes(a)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/backups", nil)
	req.Header.Set("Authorization", "Bearer test")
	rec := httptest.NewRecorder()
	a.Mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("POST /v1/backups status = %d, want 502 (body: %s)", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") != "30" {
		t.Fatalf("Retry-After = %q, want 30", rec.Header().Get("Retry-After"))
	}
	var body apierr.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != "object_storage_unreachable" {
		t.Fatalf("error code = %q, want object_storage_unreachable", body.Code)
	}

	unsetBackups := newTestBackups(t, objectstore.Settings{}, Settings{
		SchedulePreset: "daily", Timezone: "UTC", Retention: Retention{KeepLast: 1},
	}, &fakeRunStore{})
	a2 := api.New(nil, unsetBackups.d.Settings, apierr.NewErrors(), "test")
	a2.Authenticate(func(context.Context, db.DBTX, string) (*authz.Principal, error) {
		return authz.NewPrincipal(uuid.Nil, "admin", []string{authz.SuperAdmin}, nil), nil
	})
	unsetBackups.routes(a2)
	req2 := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/backups", nil)
	req2.Header.Set("Authorization", "Bearer test")
	rec2 := httptest.NewRecorder()
	a2.Mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusConflict {
		t.Fatalf("POST /v1/backups unset status = %d, want 409 (body: %s)", rec2.Code, rec2.Body.String())
	}
	var body2 apierr.ErrorBody
	if err := json.Unmarshal(rec2.Body.Bytes(), &body2); err != nil {
		t.Fatal(err)
	}
	if body2.Code != "object_storage_unset" {
		t.Fatalf("unset error code = %q, want object_storage_unset", body2.Code)
	}
}

func TestParseScheduleAndNextPrev(t *testing.T) {
	base := time.Date(2026, 5, 1, 10, 7, 30, 0, time.UTC) // Friday
	cases := []struct {
		expr     string
		wantNext time.Time
		wantPrev time.Time
	}{
		{
			expr:     "minutely",
			wantNext: time.Date(2026, 5, 1, 10, 8, 0, 0, time.UTC),
			wantPrev: time.Date(2026, 5, 1, 10, 7, 0, 0, time.UTC),
		},
		{
			expr:     "hourly",
			wantNext: time.Date(2026, 5, 1, 11, 0, 0, 0, time.UTC),
			wantPrev: time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC),
		},
		{
			expr:     "daily",
			wantNext: time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC),
			wantPrev: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			expr:     "weekly",
			wantNext: time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC),
			wantPrev: time.Date(2026, 4, 27, 0, 0, 0, 0, time.UTC),
		},
		{
			expr:     "monthly",
			wantNext: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC),
			wantPrev: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			expr:     "*:0/15",
			wantNext: time.Date(2026, 5, 1, 10, 15, 0, 0, time.UTC),
			wantPrev: time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC),
		},
		{
			expr:     "02:00",
			wantNext: time.Date(2026, 5, 2, 2, 0, 0, 0, time.UTC),
			wantPrev: time.Date(2026, 5, 1, 2, 0, 0, 0, time.UTC),
		},
		{
			expr:     "mon..fri 03:30",
			wantNext: time.Date(2026, 5, 4, 3, 30, 0, 0, time.UTC),
			wantPrev: time.Date(2026, 5, 1, 3, 30, 0, 0, time.UTC),
		},
		{
			expr:     "sat 04:00",
			wantNext: time.Date(2026, 5, 2, 4, 0, 0, 0, time.UTC),
			wantPrev: time.Date(2026, 4, 25, 4, 0, 0, 0, time.UTC),
		},
		{
			expr:     "*-*-01 00:00",
			wantNext: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC),
			wantPrev: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			expr:     "fri..mon 12:00",
			wantNext: time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC),
			wantPrev: time.Date(2026, 4, 27, 12, 0, 0, 0, time.UTC),
		},
		{
			expr:     "*-02-29 01:00",
			wantNext: time.Date(2028, 2, 29, 1, 0, 0, 0, time.UTC),
			wantPrev: time.Date(2024, 2, 29, 1, 0, 0, 0, time.UTC),
		},
	}

	for _, tc := range cases {
		t.Run(tc.expr, func(t *testing.T) {
			s, err := ParseSchedule(tc.expr)
			if err != nil {
				t.Fatalf("ParseSchedule(%q): %v", tc.expr, err)
			}
			gotNext, ok := s.Next(base)
			if !ok || !gotNext.Equal(tc.wantNext) {
				t.Errorf("Next(%v) = (%v, %v), want %v", base, gotNext, ok, tc.wantNext)
			}
			gotPrev, ok := s.LastAtOrBefore(base)
			if !ok || !gotPrev.Equal(tc.wantPrev) {
				t.Errorf("LastAtOrBefore(%v) = (%v, %v), want %v", base, gotPrev, ok, tc.wantPrev)
			}
			// Round-trip invariant: Next(LastAtOrBefore(base)) must equal Next(base).
			afterPrev, ok := s.Next(gotPrev)
			if !ok || !afterPrev.Equal(gotNext) {
				t.Errorf("Next(LastAtOrBefore(%v)) = %v, want %v", base, afterPrev, gotNext)
			}
		})
	}

	for _, bad := range []string{"", "never", "25:00", "12:60", "12:00:30", "*-13-01 00:00", "foo 02:00", "02:00 03:00", "*:0/0"} {
		if _, err := ParseSchedule(bad); err == nil {
			t.Errorf("ParseSchedule(%q) succeeded, want error", bad)
		}
	}
}

func TestSelectSurplusProxmoxRetention(t *testing.T) {
	runAt := func(id int64, iso string) store.BackupRun {
		ts, err := time.Parse(time.RFC3339, iso)
		if err != nil {
			t.Fatal(err)
		}
		return store.BackupRun{ID: id, Status: "done", StartedAt: ts}
	}
	idsOf := func(runs []store.BackupRun) []int64 {
		out := make([]int64, len(runs))
		for i, r := range runs {
			out[i] = r.ID
		}
		slices.Sort(out)
		return out
	}

	t.Run("all zeros keeps everything", func(t *testing.T) {
		runs := []store.BackupRun{
			runAt(1, "2026-05-01T00:00:00Z"),
			runAt(2, "2026-05-02T00:00:00Z"),
		}
		if got := SelectSurplus(runs, Retention{}, time.UTC); len(got) != 0 {
			t.Fatalf("got surplus %v, want empty", idsOf(got))
		}
	})

	t.Run("keep_last covers bucket so keep_daily moves to earlier day", func(t *testing.T) {
		runs := []store.BackupRun{
			runAt(1, "2026-05-02T12:00:00Z"), // kept by keep_last (covers May 2)
			runAt(2, "2026-05-02T10:00:00Z"), // pruned (May 2 already covered)
			runAt(3, "2026-05-01T12:00:00Z"), // kept by keep_daily
			runAt(4, "2026-04-30T12:00:00Z"), // pruned
		}
		surplus := SelectSurplus(runs, Retention{KeepLast: 1, KeepDaily: 1}, time.UTC)
		if got := idsOf(surplus); !slices.Equal(got, []int64{2, 4}) {
			t.Fatalf("surplus = %v, want [2 4]", got)
		}
	})

	t.Run("empty days do not consume quota", func(t *testing.T) {
		runs := []store.BackupRun{
			runAt(1, "2026-05-10T12:00:00Z"),
			runAt(2, "2026-05-10T08:00:00Z"), // same day -> pruned
			runAt(3, "2026-05-05T12:00:00Z"), // 5-day gap -> still kept
			runAt(4, "2026-05-01T12:00:00Z"), // 4-day gap -> still kept
			runAt(5, "2026-04-20T12:00:00Z"), // 4th distinct day -> pruned
		}
		surplus := SelectSurplus(runs, Retention{KeepDaily: 3}, time.UTC)
		if got := idsOf(surplus); !slices.Equal(got, []int64{2, 5}) {
			t.Fatalf("surplus = %v, want [2 5]", got)
		}
	})

	t.Run("iso week Monday boundary and multi-tier cascade", func(t *testing.T) {
		// 2026-05-06 is Wed (W19), 2026-05-04 is Mon (W19), 2026-05-03 is Sun (W18), 2026-04-26 is Sun (W17),
		// 2026-03-15 is Mar, 2025-12-20 is 2025.
		runs := []store.BackupRun{
			runAt(1, "2026-05-06T14:00:00Z"), // keep_hourly (1) -> covers W19, May, 2026
			runAt(2, "2026-05-06T13:00:00Z"), // pruned (same day & hour quota full)
			runAt(3, "2026-05-04T10:00:00Z"), // keep_daily (1) -> Mon W19
			runAt(4, "2026-05-03T10:00:00Z"), // keep_weekly (1) -> Sun W18
			runAt(5, "2026-04-26T10:00:00Z"), // keep_monthly (1) -> Apr (W17)
			runAt(6, "2026-04-10T10:00:00Z"), // pruned (Apr already covered)
			runAt(7, "2025-12-20T10:00:00Z"), // keep_yearly (1) -> 2025
			runAt(8, "2025-06-01T10:00:00Z"), // pruned (2025 already covered)
		}
		policy := Retention{KeepHourly: 1, KeepDaily: 1, KeepWeekly: 1, KeepMonthly: 1, KeepYearly: 1}
		surplus := SelectSurplus(runs, policy, time.UTC)
		if got := idsOf(surplus); !slices.Equal(got, []int64{2, 6, 8}) {
			t.Fatalf("surplus = %v, want [2 6 8]", got)
		}
	})

	t.Run("timezone affects day buckets", func(t *testing.T) {
		shanghai, err := time.LoadLocation("Asia/Shanghai")
		if err != nil {
			t.Fatal(err)
		}
		// 15:30Z is 23:30+08 (May 1); 16:30Z is 00:30+08 (May 2).
		runs := []store.BackupRun{
			runAt(1, "2026-05-01T16:30:00Z"),
			runAt(2, "2026-05-01T15:30:00Z"),
		}
		// In UTC both are May 1 -> keep_daily=1 prunes #2.
		if got := idsOf(SelectSurplus(runs, Retention{KeepDaily: 1}, time.UTC)); !slices.Equal(got, []int64{2}) {
			t.Fatalf("UTC surplus = %v, want [2]", got)
		}
		// In Asia/Shanghai they fall on May 2 and May 1 -> keep_daily=2 keeps both.
		if got := idsOf(SelectSurplus(runs, Retention{KeepDaily: 2}, shanghai)); len(got) != 0 {
			t.Fatalf("Shanghai surplus = %v, want empty", got)
		}
	})
}

func TestScheduledTriggerNoDoubleFireNoBackfillAndManualIndependent(t *testing.T) {
	backend := s3mem.New()
	if err := backend.CreateBucket("idekube"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)

	oss := objectstore.Settings{
		Endpoint: srv.URL, Region: "us-east-1", Bucket: "idekube",
		AccessKey: "k", SecretKey: "s", PathStyle: true,
	}
	now := time.Date(2026, 5, 1, 1, 55, 0, 0, time.UTC)
	runs := &fakeRunStore{now: func() time.Time { return now }}
	b := newTestBackups(t, oss, Settings{
		SchedulePreset: "custom", Schedule: "02:00", Timezone: "UTC",
		Retention: Retention{KeepDaily: 7},
	}, runs)
	b.now = func() time.Time { return now }

	// Manual backup at 01:55 must NOT suppress the 02:00 scheduled run.
	if err := b.scheduled(t.Context(), &jobs.Job{Kind: take, Payload: json.RawMessage(`{"by":"admin"}`)}); err != nil {
		t.Fatal(err)
	}
	if runs.startCalls != 1 {
		t.Fatalf("expected 1 manual run, got %d", runs.startCalls)
	}

	// At 01:59 (before 02:00): scheduled check does nothing.
	now = time.Date(2026, 5, 1, 1, 59, 0, 0, time.UTC)
	if err := b.scheduled(t.Context(), &jobs.Job{Kind: take}); err != nil {
		t.Fatal(err)
	}
	if runs.startCalls != 1 {
		t.Fatalf("unexpected run before schedule: %d", runs.startCalls)
	}

	// At 02:00:10: scheduled slot is due and runs once.
	now = time.Date(2026, 5, 1, 2, 0, 10, 0, time.UTC)
	if err := b.scheduled(t.Context(), &jobs.Job{Kind: take}); err != nil {
		t.Fatal(err)
	}
	if runs.startCalls != 2 {
		t.Fatalf("expected scheduled run at 02:00:10, got startCalls=%d", runs.startCalls)
	}

	// At 02:01:10: same slot must NOT double-fire.
	now = time.Date(2026, 5, 1, 2, 1, 10, 0, time.UTC)
	if err := b.scheduled(t.Context(), &jobs.Job{Kind: take}); err != nil {
		t.Fatal(err)
	}
	if runs.startCalls != 2 {
		t.Fatalf("slot double-fired at 02:01:10: startCalls=%d", runs.startCalls)
	}

	// After downtime/restart at 09:00 next day: stale 02:00 slot must NOT backfill.
	now = time.Date(2026, 5, 2, 9, 0, 0, 0, time.UTC)
	if err := b.scheduled(t.Context(), &jobs.Job{Kind: take}); err != nil {
		t.Fatal(err)
	}
	if runs.startCalls != 2 {
		t.Fatalf("stale slot backfilled after restart: startCalls=%d", runs.startCalls)
	}
}

func TestLegacyBackupSettingsMigrate(t *testing.T) {
	s := Section.Defaults()
	if err := json.Unmarshal([]byte(`{"every_hours": 0, "keep": 14}`), &s); err != nil {
		t.Fatalf("unmarshal legacy off: %v", err)
	}
	if s.SchedulePreset != "off" || s.Retention.KeepLast != 14 || s.Retention.KeepDaily != 0 {
		t.Fatalf("unexpected migration: %+v", s)
	}

	s2 := Section.Defaults()
	if err := json.Unmarshal([]byte(`{"every_hours": 6, "keep": 5}`), &s2); err != nil {
		t.Fatalf("unmarshal legacy 6h: %v", err)
	}
	if s2.SchedulePreset != "custom" || s2.Schedule != "0/6:00" || s2.Retention.KeepLast != 5 {
		t.Fatalf("unexpected 6h migration: %+v", s2)
	}
	if err := s2.Validate(); err != nil {
		t.Fatalf("migrated 6h settings failed validation: %v", err)
	}
}

func TestSchedulePreviewEndpoint(t *testing.T) {
	fixed := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	b := newTestBackups(t, objectstore.Settings{}, Settings{
		SchedulePreset: "daily", Timezone: "UTC", Retention: Retention{KeepDaily: 7},
	}, &fakeRunStore{})
	b.now = func() time.Time { return fixed }

	a := api.New(nil, b.d.Settings, apierr.NewErrors(), "test")
	a.Authenticate(func(context.Context, db.DBTX, string) (*authz.Principal, error) {
		return authz.NewPrincipal(uuid.Nil, "admin", []string{authz.SuperAdmin}, nil), nil
	})
	b.routes(a)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/backups/schedule/preview?count=3", nil)
	req.Header.Set("Authorization", "Bearer test")
	rec := httptest.NewRecorder()
	a.Mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out SchedulePreview
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Enabled || out.Schedule != "daily" || len(out.NextRuns) != 3 {
		t.Fatalf("unexpected preview: %+v", out)
	}
	wantFirst := time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)
	if !out.NextRuns[0].Equal(wantFirst) {
		t.Fatalf("first run = %v, want %v", out.NextRuns[0], wantFirst)
	}

	badReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/backups/schedule/preview?schedule=bogus", nil)
	badReq.Header.Set("Authorization", "Bearer test")
	badRec := httptest.NewRecorder()
	a.Mux.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid schedule status = %d, want 422", badRec.Code)
	}
}

func TestBackupPersistsNameBeforeUploadAndPruneSweepsOrphans(t *testing.T) {
	backend := s3mem.New()
	if err := backend.CreateBucket("idekube"); err != nil {
		t.Fatal(err)
	}
	fakes3 := gofakes3.New(backend).Server()
	var nameSeenBeforePut atomic.Bool
	runs := &fakeRunStore{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			runs.mu.Lock()
			if len(runs.runs) > 0 && runs.runs[len(runs.runs)-1].Name != "" {
				nameSeenBeforePut.Store(true)
			}
			runs.mu.Unlock()
		}
		fakes3.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	oss := objectstore.Settings{
		Endpoint: srv.URL, Region: "us-east-1", Bucket: "idekube",
		AccessKey: "k", SecretKey: "s", PathStyle: true,
	}
	b := newTestBackups(t, oss, Settings{
		SchedulePreset: "daily", Timezone: "UTC", Retention: Retention{KeepLast: 5},
	}, runs)

	if err := b.scheduled(t.Context(), &jobs.Job{Kind: take, Payload: json.RawMessage(`{"by":"admin"}`)}); err != nil {
		t.Fatalf("scheduled take: %v", err)
	}
	if !nameSeenBeforePut.Load() || runs.setRunNameCalls != 1 {
		t.Fatalf("expected name persisted before Put: seen=%v calls=%d", nameSeenBeforePut.Load(), runs.setRunNameCalls)
	}

	// Seed an orphaned S3 object belonging to a crashed/failed run.
	orphanKey := "backups/20260101T000000Z-999.idekube.zst"
	if err := b.d.Objects.Put(t.Context(), orphanKey, io.NopCloser(strings.NewReader("orphan-bytes"))); err != nil {
		t.Fatalf("seed orphan: %v", err)
	}
	runs.mu.Lock()
	runs.runs = append(runs.runs, store.BackupRun{ID: 999, Name: orphanKey, Status: "failed"})
	runs.mu.Unlock()

	pruneJob := &jobs.Job{Kind: prune}
	if err := b.pruneJob(t.Context(), pruneJob); err != nil {
		t.Fatalf("pruneJob: %v", err)
	}
	res, ok := pruneJob.Result.(map[string]int)
	if !ok || res["orphans"] != 1 || runs.pruneOldCalls != 1 {
		t.Fatalf("pruneJob result = %#v pruneOldCalls=%d, want orphans=1 pruneOldCalls=1", pruneJob.Result, runs.pruneOldCalls)
	}
	remaining, err := b.d.Objects.ListPrefix(t.Context(), "backups/")
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 1 || remaining[0].Name != runs.runs[0].Name {
		t.Fatalf("remaining objects = %+v, want only %s", remaining, runs.runs[0].Name)
	}
}
