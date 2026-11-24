package backup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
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
	mu           sync.Mutex
	nextID       int64
	runs         []store.BackupRun
	lastDoneTime time.Time

	startCalls         int
	finishDoneCalls    int
	finishFailedCalls  int
	finishCtxErr       error
	finishHasDeadline  bool
	lastFinish         store.FinishRunParams
	pruneEnqueuedCount int
	surplusCalls       int
}

func (f *fakeRunStore) abandoned(context.Context) error { return nil }

func (f *fakeRunStore) lastDone(context.Context) (time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastDoneTime, nil
}

func (f *fakeRunStore) startRun(_ context.Context, actor string) (store.BackupRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startCalls++
	f.nextID++
	run := store.BackupRun{
		ID:        f.nextID,
		Status:    "running",
		StartedAt: time.Now().UTC(),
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

func (f *fakeRunStore) surplus(_ context.Context, keep int32) ([]store.BackupRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.surplusCalls++
	var done []store.BackupRun
	for _, run := range slices.Backward(f.runs) {
		if run.Status == "done" {
			done = append(done, run)
		}
	}
	if int(keep) >= len(done) {
		return nil, nil
	}
	return done[keep:], nil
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

func TestModuleRegistersTakeAndPruneJobs(t *testing.T) {
	m := New(&module.Deps{})
	var names []string
	for _, k := range m.Jobs {
		names = append(names, k.Name)
	}
	if !slices.Contains(names, take) || !slices.Contains(names, prune) {
		t.Fatalf("registered jobs = %v, want %q and %q", names, take, prune)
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
	b := newTestBackups(t, oss, Settings{EveryHours: 24, Keep: 7}, runs)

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
	b := newTestBackups(t, oss, Settings{EveryHours: 24, Keep: 7}, runs)

	// Record 2 prior failures so the Put failure inside scheduled is the 3rd and opens the circuit.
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
	b := newTestBackups(t, oss, Settings{EveryHours: 24, Keep: 1}, runs)

	var takeCount int
	b.take = func(_ context.Context, w io.Writer) (Manifest, error) {
		takeCount++
		_, err := io.WriteString(w, "snapshot-bytes")
		return Manifest{Format: Format, Tables: []string{"users"}}, err
	}

	// Take two backups; backup.take succeeds and enqueues backup.prune without calling surplus/prune inline.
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
	if runs.surplusCalls != 0 {
		t.Fatalf("backup.take must not run prune inline, surplusCalls=%d", runs.surplusCalls)
	}

	// First pruneJob attempt fails on OSS 500 without touching takeCount.
	pruneJob := &jobs.Job{Kind: prune}
	err := b.pruneJob(t.Context(), pruneJob)
	apiErr, ok := errors.AsType[*apierr.Error](err)
	if !ok || apiErr.Status != http.StatusBadGateway || apiErr.Code != "object_storage_unreachable" {
		t.Fatalf("pruneJob on 500: got %v, want 502 object_storage_unreachable", err)
	}
	if takeCount != 2 {
		t.Fatalf("takeCount changed during prune failure: %d", takeCount)
	}

	// OSS recovers; retrying pruneJob deletes only the surplus backup and marks it pruned.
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

	// Running pruneJob again is an idempotent no-op.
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
	b := newTestBackups(t, oss, Settings{EveryHours: 24, Keep: 1}, runs)
	tripBreaker(t, b.d.Objects)

	// Scheduled backup.take skips gracefully without starting a DB snapshot.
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

	// On-demand backup.take fails fast with 502 object_storage_unreachable without StartRun.
	manualJob := &jobs.Job{Kind: take, Payload: json.RawMessage(`{"by":"admin"}`)}
	err := b.scheduled(t.Context(), manualJob)
	if apiErr, ok := errors.AsType[*apierr.Error](err); !ok || apiErr.Status != http.StatusBadGateway || apiErr.Code != "object_storage_unreachable" || apiErr.RetryAfter != 30 {
		t.Fatalf("manual backup.take with open circuit: got %v", err)
	}
	if runs.startCalls != 0 {
		t.Fatalf("expected 0 StartRun calls on degraded manual take, got %d", runs.startCalls)
	}

	// pruneJob with surplus runs fails fast when OSS circuit is open.
	runs.runs = []store.BackupRun{
		{ID: 1, Name: "backups/1.zst", Status: "done"},
		{ID: 2, Name: "backups/2.zst", Status: "done"},
	}
	err = b.pruneJob(t.Context(), &jobs.Job{Kind: prune})
	if apiErr, ok := errors.AsType[*apierr.Error](err); !ok || apiErr.Status != http.StatusBadGateway || apiErr.Code != "object_storage_unreachable" || apiErr.RetryAfter != 30 {
		t.Fatalf("pruneJob with open circuit: got %v", err)
	}

	// POST /v1/backups fails fast with 502 object_storage_unreachable + Retry-After when circuit is open.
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

	// POST /v1/backups still returns 409 object_storage_unset when object storage is unconfigured.
	unsetBackups := newTestBackups(t, objectstore.Settings{}, Settings{EveryHours: 24, Keep: 1}, &fakeRunStore{})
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
