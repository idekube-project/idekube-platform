package objectstore

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
)

func newTestStore(t *testing.T, initial Settings) (*Store, func(Settings), *time.Time) {
	t.Helper()
	var mu sync.RWMutex
	cur := initial
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	s := &Store{
		read: func() Settings {
			mu.RLock()
			defer mu.RUnlock()
			return cur
		},
		http:      newHTTPClient(),
		threshold: breakerThreshold,
		cooldown:  breakerCooldown,
		now: func() time.Time {
			mu.RLock()
			defer mu.RUnlock()
			return now
		},
	}
	update := func(next Settings) {
		mu.Lock()
		cur = next
		mu.Unlock()
	}
	return s, update, &now
}

func newFakeS3(t *testing.T, bucket string) *httptest.Server {
	t.Helper()
	backend := s3mem.New()
	if err := backend.CreateBucket(bucket); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	return srv
}

func settingsFor(endpoint string) Settings {
	return Settings{
		Endpoint:  endpoint,
		Region:    "us-east-1",
		Bucket:    "idekube",
		Prefix:    "pfx/",
		AccessKey: "key",
		SecretKey: "secret",
		PathStyle: true,
	}
}

func TestClientCachingAndInvalidation(t *testing.T) {
	srv := newFakeS3(t, "idekube")
	cfg := settingsFor(srv.URL)
	dyn, update, _ := newTestStore(t, cfg)
	_, c1, err := dyn.clientFor("")
	if err != nil {
		t.Fatal(err)
	}
	_, c2, err := dyn.clientFor("")
	if err != nil {
		t.Fatal(err)
	}
	if c1 != c2 {
		t.Fatal("expected identical *s3.Client to be reused for same (Settings, endpoint)")
	}

	// A worker override endpoint gets its own cached client.
	_, cw1, err := dyn.clientFor("http://worker-oss.local:8333")
	if err != nil {
		t.Fatal(err)
	}
	_, cw2, err := dyn.clientFor("http://worker-oss.local:8333")
	if err != nil {
		t.Fatal(err)
	}
	if cw1 != cw2 || cw1 == c1 {
		t.Fatal("expected distinct cached *s3.Client per endpoint")
	}

	// Presign / PresignPut also hit the cache without replacing clients.
	if _, err := dyn.Presign(t.Context(), "a.txt", time.Minute, "http://worker-oss.local:8333"); err != nil {
		t.Fatal(err)
	}
	if _, err := dyn.PresignPut(t.Context(), "a.txt", time.Minute, ""); err != nil {
		t.Fatal(err)
	}
	_, cw3, _ := dyn.clientFor("http://worker-oss.local:8333")
	if cw3 != cw1 {
		t.Fatal("presign unexpectedly replaced cached client")
	}

	// Changing settings invalidates the cache so rotated credentials take effect.
	next := cfg
	next.AccessKey = "rotated"
	update(next)
	_, c3, err := dyn.clientFor("")
	if err != nil {
		t.Fatal(err)
	}
	if c3 == c1 {
		t.Fatal("expected *s3.Client cache to invalidate when Settings change")
	}
}

func TestDeleteAllBatchingWithFakeS3(t *testing.T) {
	srv := newFakeS3(t, "idekube")
	o, _, _ := newTestStore(t, settingsFor(srv.URL))

	for i := range 25 {
		key := fmt.Sprintf("drop/item-%02d.txt", i)
		if err := o.Put(t.Context(), key, strings.NewReader("payload")); err != nil {
			t.Fatalf("put %s: %v", key, err)
		}
	}
	if err := o.Put(t.Context(), "keep/stay.txt", strings.NewReader("stay")); err != nil {
		t.Fatal(err)
	}

	if err := o.DeleteAll(t.Context(), "drop/"); err != nil {
		t.Fatalf("DeleteAll: %v", err)
	}
	size, err := o.Size(t.Context(), "drop/")
	if err != nil {
		t.Fatal(err)
	}
	if size != 0 {
		t.Fatalf("remaining size under drop/ = %d, want 0", size)
	}
	rc, err := o.Open(t.Context(), "keep/stay.txt")
	if err != nil {
		t.Fatalf("keep/stay.txt missing: %v", err)
	}
	_ = rc.Close()
}

func TestDeleteAllChunksOver1000AndChecksErrors(t *testing.T) {
	type xmlObject struct {
		Key string `xml:"Key"`
	}
	type xmlDeleteReq struct {
		Objects []xmlObject `xml:"Object"`
	}

	var (
		mu              sync.Mutex
		batchSizes      []int
		singleDeletes   int
		injectDelErr    string
		totalListedKeys = 2500
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2":
			var b strings.Builder
			b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>idekube</Name><IsTruncated>false</IsTruncated>`)
			for i := range totalListedKeys {
				fmt.Fprintf(&b, `<Contents><Key>pfx/big/k-%04d</Key><Size>1</Size></Contents>`, i)
			}
			b.WriteString(`</ListBucketResult>`)
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, b.String())
		case r.Method == http.MethodPost && r.URL.Query().Has("delete"):
			raw, _ := io.ReadAll(r.Body)
			var req xmlDeleteReq
			if err := xml.Unmarshal(raw, &req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			batchSizes = append(batchSizes, len(req.Objects))
			errCode := injectDelErr
			mu.Unlock()
			w.Header().Set("Content-Type", "application/xml")
			if errCode != "" {
				_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><DeleteResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Error><Key>%s</Key><Code>%s</Code><Message>failed</Message></Error></DeleteResult>`,
					req.Objects[0].Key, errCode)
				return
			}
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><DeleteResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></DeleteResult>`)
		case r.Method == http.MethodDelete:
			mu.Lock()
			singleDeletes++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected request: "+r.Method+" "+r.URL.String(), http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)

	o, _, _ := newTestStore(t, settingsFor(srv.URL))
	if err := o.DeleteAll(t.Context(), "big/"); err != nil {
		t.Fatalf("DeleteAll: %v", err)
	}
	if singleDeletes != 0 {
		t.Fatalf("expected 0 single DeleteObject calls, got %d", singleDeletes)
	}
	want := []int{1000, 1000, 500}
	if len(batchSizes) != len(want) {
		t.Fatalf("batchSizes = %v, want %v", batchSizes, want)
	}
	for i := range want {
		if batchSizes[i] != want[i] {
			t.Fatalf("batchSizes = %v, want %v", batchSizes, want)
		}
	}

	// Partial client error in out.Errors returns an error without opening the breaker.
	mu.Lock()
	totalListedKeys = 2
	injectDelErr = "AccessDenied"
	mu.Unlock()
	err := o.DeleteAll(t.Context(), "big/")
	if err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Fatalf("expected AccessDenied error, got %v", err)
	}
	if !o.Available() {
		t.Fatal("client delete error should not trip circuit breaker")
	}

	// Partial server error (InternalError) classifies as object_storage_unreachable and records failure.
	mu.Lock()
	injectDelErr = "InternalError"
	mu.Unlock()
	err = o.DeleteAll(t.Context(), "big/")
	apiErr, ok := errors.AsType[*apierr.Error](err)
	if !ok || apiErr.Code != "object_storage_unreachable" || apiErr.Status != http.StatusBadGateway {
		t.Fatalf("expected 502 object_storage_unreachable, got %v", err)
	}
}

func TestCircuitBreakerOpenHalfOpenRecoveryAndReset(t *testing.T) {
	var (
		failMode   atomic.Int32 // 0 = ok, 1 = 500, 2 = 404
		hits       atomic.Int32
		probeEnter = make(chan struct{}, 4)
		probeGate  atomic.Pointer[chan struct{}]
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if ch := probeGate.Load(); ch != nil {
			probeEnter <- struct{}{}
			<-*ch
		}
		switch failMode.Load() {
		case 1:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `<Error><Code>InternalError</Code><Message>down</Message></Error>`)
		case 2:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `<Error><Code>NoSuchKey</Code><Message>missing</Message></Error>`)
		default:
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusOK)
				return
			}
			if r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2" {
				w.Header().Set("Content-Type", "application/xml")
				_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>idekube</Name><IsTruncated>false</IsTruncated></ListBucketResult>`)
				return
			}
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(srv.Close)

	var clockMu sync.Mutex
	curTime := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	curSettings := settingsFor(srv.URL)
	var settingsMu sync.RWMutex
	o := &Store{
		read: func() Settings {
			settingsMu.RLock()
			defer settingsMu.RUnlock()
			return curSettings
		},
		http:      newHTTPClient(),
		threshold: 3,
		cooldown:  30 * time.Second,
		now: func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return curTime
		},
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		curTime = curTime.Add(d)
		clockMu.Unlock()
	}

	if !o.Available() {
		t.Fatal("expected Available() == true initially")
	}

	// 404 does not count as an outage and is not rewritten to object_storage_unreachable.
	failMode.Store(2)
	if _, err := o.Open(t.Context(), "missing"); err == nil {
		t.Fatal("expected error for 404")
	} else if apiErr, ok := errors.AsType[*apierr.Error](err); ok && apiErr.Code == "object_storage_unreachable" {
		t.Fatalf("404 must not be classified as object_storage_unreachable: %v", err)
	}
	if !o.Available() {
		t.Fatal("404 must not open circuit breaker")
	}

	// 3 consecutive 500s open the breaker.
	failMode.Store(1)
	for i := range 3 {
		_, err := o.Size(t.Context(), "x/")
		apiErr, ok := errors.AsType[*apierr.Error](err)
		if !ok || apiErr.Status != http.StatusBadGateway || apiErr.Code != "object_storage_unreachable" {
			t.Fatalf("failure %d: got %v, want 502 object_storage_unreachable", i+1, err)
		}
		if i < 2 && !o.Available() {
			t.Fatalf("breaker opened prematurely on failure %d", i+1)
		}
		if i == 2 && apiErr.RetryAfter != 30 {
			t.Fatalf("expected RetryAfter=30 when circuit opens, got %d", apiErr.RetryAfter)
		}
	}
	if o.Available() {
		t.Fatal("expected Available() == false after threshold failures")
	}

	// While open, operations fail fast with RetryAfter=30 and zero server hits.
	beforeHits := hits.Load()
	for name, fn := range map[string]func() error{
		"Put":       func() error { return o.Put(t.Context(), "k", strings.NewReader("v")) },
		"Open":      func() error { _, err := o.Open(t.Context(), "k"); return err },
		"Delete":    func() error { return o.Delete(t.Context(), "k") },
		"Size":      func() error { _, err := o.Size(t.Context(), "k"); return err },
		"DeleteAll": func() error { return o.DeleteAll(t.Context(), "k") },
	} {
		err := fn()
		apiErr, ok := errors.AsType[*apierr.Error](err)
		if !ok || apiErr.Status != http.StatusBadGateway || apiErr.Code != "object_storage_unreachable" || apiErr.RetryAfter != 30 {
			t.Fatalf("%s while open: got %v, want 502 object_storage_unreachable with RetryAfter=30", name, err)
		}
	}
	if hits.Load() != beforeHits {
		t.Fatalf("expected 0 hits while circuit open, got %d", hits.Load()-beforeHits)
	}

	// Advance past cooldown -> half-open allows exactly one probe at a time.
	advance(31 * time.Second)
	if !o.Available() {
		t.Fatal("expected Available() == true after cooldown")
	}
	gate := make(chan struct{})
	probeGate.Store(&gate)
	probeDone := make(chan error, 1)
	go func() {
		_, err := o.Size(t.Context(), "probe/")
		probeDone <- err
	}()
	<-probeEnter

	// While probe is in flight, concurrent callers fail fast.
	if o.Available() {
		t.Fatal("expected Available() == false while half-open probe is in flight")
	}
	concurrentErr := o.Delete(t.Context(), "other")
	if apiErr, ok := errors.AsType[*apierr.Error](concurrentErr); !ok || apiErr.Code != "object_storage_unreachable" || apiErr.RetryAfter != 30 {
		t.Fatalf("concurrent call during probe: got %v", concurrentErr)
	}

	// Let probe fail -> circuit immediately re-opens for another cooldown.
	probeGate.Store(nil)
	close(gate)
	if err := <-probeDone; err == nil {
		t.Fatal("expected failed probe to return error")
	}
	if o.Available() {
		t.Fatal("expected circuit to re-open after failed half-open probe")
	}

	// Check bypasses open circuit and immediately recovers when server is healthy.
	failMode.Store(0)
	if err := o.Check(t.Context()); err != nil {
		t.Fatalf("Check on recovered server: %v", err)
	}
	if !o.Available() {
		t.Fatal("expected successful Check to close circuit immediately")
	}

	// Re-open circuit and verify settings change resets it immediately.
	failMode.Store(1)
	for range 3 {
		_ = o.Delete(t.Context(), "k")
	}
	if o.Available() {
		t.Fatal("expected circuit open before settings change")
	}
	settingsMu.Lock()
	curSettings.Prefix = "new-prefix/"
	settingsMu.Unlock()
	if !o.Available() {
		t.Fatal("expected Settings change to reset circuit breaker immediately")
	}
}

func TestCheckBoundedTimeoutAndUnset(t *testing.T) {
	// Unset settings keep 409 object_storage_unset and Available() == false.
	unset, _, _ := newTestStore(t, Settings{})
	if unset.Configured() || unset.Available() {
		t.Fatal("unset store must report Configured()=false and Available()=false")
	}
	if err := unset.Check(t.Context()); err == nil {
		t.Fatal("expected Unset error")
	} else if apiErr, ok := errors.AsType[*apierr.Error](err); !ok || apiErr.Status != http.StatusConflict || apiErr.Code != "object_storage_unset" {
		t.Fatalf("got %v, want 409 object_storage_unset", err)
	}

	// Verify withBoundedTimeout caps long/absent deadlines and preserves shorter ones.
	bounded, cancel := withBoundedTimeout(context.Background(), checkTimeout)
	defer cancel()
	dl, ok := bounded.Deadline()
	if !ok || time.Until(dl) > checkTimeout+time.Second {
		t.Fatalf("expected bounded deadline <= %v, got %v (ok=%v)", checkTimeout, time.Until(dl), ok)
	}
	shortCtx, shortCancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer shortCancel()
	shorter, cancel2 := withBoundedTimeout(shortCtx, checkTimeout)
	defer cancel2()
	dl2, _ := shorter.Deadline()
	if time.Until(dl2) > 200*time.Millisecond {
		t.Fatalf("expected shorter caller deadline preserved, got %v", time.Until(dl2))
	}

	// Check against a hanging server fails on caller's short timeout and records failure.
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() {
		close(block)
		srv.Close()
	})
	o, _, _ := newTestStore(t, settingsFor(srv.URL))
	ctx, c := context.WithTimeout(t.Context(), 80*time.Millisecond)
	defer c()
	err := o.Check(ctx)
	apiErr, ok := errors.AsType[*apierr.Error](err)
	if !ok || apiErr.Status != http.StatusBadGateway || apiErr.Code != "object_storage_unreachable" {
		t.Fatalf("Check on hanging server: got %v, want 502 object_storage_unreachable", err)
	}
}

func TestCancelledAndLocalReaderErrorsDoNotTripBreaker(t *testing.T) {
	srv := newFakeS3(t, "idekube")
	o, _, _ := newTestStore(t, settingsFor(srv.URL))

	// Local reader error in Put must not trip breaker or masquerade as object_storage_unreachable.
	boom := errors.New("database snapshot failed")
	for range 4 {
		err := o.Put(t.Context(), "broken", errReader{err: boom})
		if err == nil {
			t.Fatal("expected error from failing reader")
		}
		if apiErr, ok := errors.AsType[*apierr.Error](err); ok && apiErr.Code == "object_storage_unreachable" {
			t.Fatalf("local reader error misclassified as object_storage_unreachable: %v", err)
		}
	}
	if !o.Available() {
		t.Fatal("local reader errors must not open circuit breaker")
	}

	// Cancelled caller context must not trip breaker.
	for range 4 {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := o.Delete(ctx, "x")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	}
	if !o.Available() {
		t.Fatal("caller context.Canceled must not open circuit breaker")
	}
	if got := ErrUnavailable().GetHeaders().Get("Retry-After"); got != strconv.Itoa(int(breakerCooldown/time.Second)) {
		t.Fatalf("ErrUnavailable Retry-After = %q, want %d", got, int(breakerCooldown/time.Second))
	}
}

func TestClientCacheBoundedAndEvictEndpoint(t *testing.T) {
	srv := newFakeS3(t, "idekube")
	o, _, _ := newTestStore(t, settingsFor(srv.URL))

	// Seed default client first.
	_, defClient, err := o.clientFor("")
	if err != nil {
		t.Fatal(err)
	}
	for i := range maxClients + 20 {
		ep := fmt.Sprintf("http://worker-%03d.local:8333", i)
		if _, _, err := o.clientFor(ep); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(o.clients); got > maxClients {
		t.Fatalf("clients map grew to %d, want <= %d", got, maxClients)
	}
	// Default endpoint must never be evicted.
	_, defAgain, err := o.clientFor("")
	if err != nil || defAgain != defClient {
		t.Fatal("default endpoint client was evicted")
	}

	// EvictEndpoint removes a specific override client without touching the default.
	target := fmt.Sprintf("http://worker-%03d.local:8333", maxClients+19)
	_, before, _ := o.clientFor(target)
	o.EvictEndpoint(target)
	_, after, _ := o.clientFor(target)
	if after == before {
		t.Fatal("EvictEndpoint did not evict override client")
	}
	o.EvictEndpoint(srv.URL)
	_, defStill, _ := o.clientFor("")
	if defStill != defClient {
		t.Fatal("EvictEndpoint must not evict default endpoint client")
	}
}

func TestListWalkAndDeletePrefix(t *testing.T) {
	srv := newFakeS3(t, "idekube")
	o, _, _ := newTestStore(t, settingsFor(srv.URL))

	for _, name := range []string{"archives/v1/a.bin", "archives/v1/b.bin", "archives/v2/c.bin", "backups/keep.zst"} {
		if err := o.Put(t.Context(), name, strings.NewReader("hello")); err != nil {
			t.Fatalf("Put %s: %v", name, err)
		}
	}

	objs, err := o.ListPrefix(t.Context(), "archives/")
	if err != nil {
		t.Fatalf("ListPrefix: %v", err)
	}
	if len(objs) != 3 {
		t.Fatalf("ListPrefix got %d objects (%+v), want 3", len(objs), objs)
	}
	for _, obj := range objs {
		if !strings.HasPrefix(obj.Name, "archives/") || obj.Size != 5 {
			t.Fatalf("unexpected object metadata (prefix should be stripped): %+v", obj)
		}
	}

	// Early stop from WalkPrefix returns the callback error without tripping the breaker.
	stopErr := errors.New("stop")
	var seen int
	err = o.WalkPrefix(t.Context(), "archives/", func(Object) error {
		seen++
		return stopErr
	})
	if !errors.Is(err, stopErr) || seen != 1 {
		t.Fatalf("WalkPrefix early stop = (%v, seen=%d)", err, seen)
	}
	if !o.Available() {
		t.Fatal("WalkPrefix callback error must not trip circuit breaker")
	}

	if err := o.DeletePrefix(t.Context(), "archives/v1/"); err != nil {
		t.Fatalf("DeletePrefix: %v", err)
	}
	remaining, err := o.ListPrefix(t.Context(), "archives/")
	if err != nil || len(remaining) != 1 || remaining[0].Name != "archives/v2/c.bin" {
		t.Fatalf("remaining after DeletePrefix = (%+v, %v)", remaining, err)
	}
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

func TestClientDoesNotFollowRedirects(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/secret", http.StatusFound)
	}))
	defer redirector.Close()

	o, _, _ := newTestStore(t, settingsFor(redirector.URL))
	if err := o.Check(t.Context()); err == nil {
		t.Fatal("expected Check to fail on 302 redirect")
	}
	if _, err := o.Open(t.Context(), "file.bin"); err == nil {
		t.Fatal("expected Open to fail on 302 redirect")
	}
	if hits := targetHits.Load(); hits != 0 {
		t.Fatalf("objectstore followed redirect to target %d times, want 0", hits)
	}
}

func TestCircuitBreakerReleasesHalfOpenProbeOnPanic(t *testing.T) {
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `<Error><Code>InternalError</Code><Message>down</Message></Error>`)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>idekube</Name><IsTruncated>false</IsTruncated><Contents><Key>pfx/a</Key><Size>1</Size></Contents></ListBucketResult>`)
	}))
	t.Cleanup(srv.Close)

	o, _, now := newTestStore(t, settingsFor(srv.URL))
	fail.Store(true)
	for range breakerThreshold {
		_, _ = o.Size(t.Context(), "")
	}
	if o.Available() {
		t.Fatal("expected breaker open")
	}

	// Advance past cooldown and panic inside WalkPrefix callback while holding the half-open probe.
	*now = now.Add(breakerCooldown + time.Second)
	fail.Store(false)
	func() {
		defer func() { _ = recover() }()
		_ = o.WalkPrefix(t.Context(), "", func(Object) error {
			panic("callback boom")
		})
	}()

	// Probe slot must be released so the breaker is not permanently wedged.
	if !o.Available() {
		t.Fatal("breaker remained wedged after half-open probe panicked")
	}
	if objs, err := o.ListPrefix(t.Context(), ""); err != nil || len(objs) != 1 {
		t.Fatalf("recovery after panic failed: objs=%v err=%v", objs, err)
	}
}
