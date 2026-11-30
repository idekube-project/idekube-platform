package bus

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/valkey-io/valkey-go"
)

func TestBusCoalescesPendingTopics(t *testing.T) {
	b := newBus(nil, "test")

	block := make(chan struct{})
	firstEntered := make(chan struct{}, 1)
	var mu sync.Mutex
	var published []string

	b.publish = func(_ context.Context, topic string) error {
		mu.Lock()
		n := len(published)
		mu.Unlock()
		if n == 0 {
			firstEntered <- struct{}{}
			<-block
		}
		mu.Lock()
		published = append(published, topic)
		mu.Unlock()
		return nil
	}
	go b.runPublisher()

	// Kick off the first topic so the publisher goroutine blocks inside publish().
	b.PublishAfter("first")(t.Context())
	<-firstEntered

	// Flood 1,500 duplicate reconcile hints followed by settings and user.authz.
	for range 1500 {
		b.PublishAfter("reconcile")(t.Context())
	}
	b.PublishAfter("settings")(t.Context())
	b.PublishAfter("user.authz")(t.Context())
	for range 500 {
		b.PublishAfter("reconcile")(t.Context())
	}

	close(block)
	b.Close()

	// Publishing after Close must be a safe no-op, never panicking.
	b.PublishAfter("late")(t.Context())

	mu.Lock()
	got := slices.Clone(published)
	mu.Unlock()

	want := []string{"first", "reconcile", "settings", "user.authz"}
	if !slices.Equal(got, want) {
		t.Fatalf("published topics = %v, want %v", got, want)
	}
}

func TestBusStreamsNilFallback(t *testing.T) {
	var nilBus *Bus
	ctx := t.Context()

	if _, err := nilBus.StreamAdd(ctx, "events", 100, map[string]string{"k": "v"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamAdd on nil bus = %v, want ErrUnavailable", err)
	}
	if _, err := nilBus.StreamAddBounded(ctx, "events", 100, map[string]string{"k": "v"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamAddBounded on nil bus = %v, want ErrUnavailable", err)
	}
	if err := nilBus.StreamGroupCreate(ctx, "events", "g1", "0"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamGroupCreate on nil bus = %v, want ErrUnavailable", err)
	}
	if _, err := nilBus.StreamReadGroup(ctx, "events", "g1", "c1", ">", 10, 0); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamReadGroup on nil bus = %v, want ErrUnavailable", err)
	}
	if _, err := nilBus.StreamAck(ctx, "events", "g1", "1-0"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamAck on nil bus = %v, want ErrUnavailable", err)
	}
	if err := nilBus.StreamDel(ctx, "events", "1-0"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamDel on nil bus = %v, want ErrUnavailable", err)
	}
	if err := nilBus.StreamDel(ctx, "events"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamDel(empty) on nil bus = %v, want ErrUnavailable", err)
	}
	if _, _, err := nilBus.StreamAutoClaim(ctx, "events", "g1", "c1", time.Second, "0-0", 10); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamAutoClaim on nil bus = %v, want ErrUnavailable", err)
	}
	if _, err := nilBus.StreamTrimMaxLen(ctx, "events", 10); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamTrimMaxLen on nil bus = %v, want ErrUnavailable", err)
	}
}

type stubValkeyClient struct {
	valkey.Client
}

func TestBusStreamBoundedValidationAndArgs(t *testing.T) {
	ctx := t.Context()

	gotArgs := boundedStreamArgs(42, map[string]string{
		"user_id": "",
		"kind":    "login",
		"day":     "2026-11-30",
		"id":      "ev-1",
	})
	wantArgs := []string{"42", "day", "2026-11-30", "id", "ev-1", "kind", "login", "user_id", ""}
	if !slices.Equal(gotArgs, wantArgs) {
		t.Fatalf("boundedStreamArgs = %v, want %v", gotArgs, wantArgs)
	}

	nilClientBus := newBus(nil, "test")
	if _, err := nilClientBus.StreamAddBounded(ctx, "events", 10, map[string]string{"k": "v"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamAddBounded on nil client = %v, want ErrUnavailable", err)
	}
	if err := nilClientBus.StreamDel(ctx, "events", "1-0"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamDel on nil client = %v, want ErrUnavailable", err)
	}

	// Non-nil stub client panics if any Valkey RPC is attempted, proving
	// validation errors and empty StreamDel short-circuit locally.
	b := newBus(&stubValkeyClient{}, "test")
	for _, maxLen := range []int64{0, -1} {
		if _, err := b.StreamAddBounded(ctx, "events", maxLen, map[string]string{"k": "v"}); err == nil || errors.Is(err, ErrUnavailable) || errors.Is(err, ErrStreamFull) {
			t.Fatalf("StreamAddBounded(maxLen=%d) = %v, want validation error", maxLen, err)
		}
	}
	if _, err := b.StreamAddBounded(ctx, "events", 10, nil); err == nil || errors.Is(err, ErrUnavailable) || errors.Is(err, ErrStreamFull) {
		t.Fatalf("StreamAddBounded(nil fields) = %v, want validation error", err)
	}
	if _, err := b.StreamAddBounded(ctx, "events", 10, map[string]string{}); err == nil || errors.Is(err, ErrUnavailable) || errors.Is(err, ErrStreamFull) {
		t.Fatalf("StreamAddBounded(empty fields) = %v, want validation error", err)
	}
	if err := b.StreamDel(ctx, "events"); err != nil {
		t.Fatalf("StreamDel with no ids = %v, want nil", err)
	}
}

func TestBusStreamsRoundTrip(t *testing.T) {
	url := os.Getenv("IDEKUBE_TEST_VALKEY_URL")
	if url == "" {
		url = "valkey://127.0.0.1:6379/15"
	}
	ns := fmt.Sprintf("idekube_stream_test_%d", time.Now().UnixNano())
	b, err := Open(url, ns)
	if err != nil {
		t.Skipf("valkey unavailable: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := b.Client.Do(ctx, b.Client.B().Ping().Build()).Error(); err != nil {
		b.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	t.Cleanup(func() {
		dctx, dcancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = b.Client.Do(dctx, b.Client.B().Del().Key(b.StreamKey("metrics")).Build()).Error()
		dcancel()
		b.Close()
	})

	// Creating the consumer group is idempotent (MKSTREAM + BUSYGROUP).
	if err := b.StreamGroupCreate(ctx, "metrics", "workers", "0"); err != nil {
		t.Fatalf("StreamGroupCreate: %v", err)
	}
	if err := b.StreamGroupCreate(ctx, "metrics", "workers", "0"); err != nil {
		t.Fatalf("second StreamGroupCreate must be idempotent: %v", err)
	}

	// Empty blocking read times out cleanly with (nil, nil).
	entries, err := b.StreamReadGroup(ctx, "metrics", "workers", "c1", ">", 10, 50*time.Millisecond)
	if err != nil || len(entries) != 0 {
		t.Fatalf("empty StreamReadGroup = (%v, %v), want (nil, nil)", entries, err)
	}

	var ids []string
	for i := range 5 {
		id, err := b.StreamAdd(ctx, "metrics", 1000, map[string]string{"n": fmt.Sprint(i)})
		if err != nil || id == "" {
			t.Fatalf("StreamAdd %d = (%q, %v)", i, id, err)
		}
		ids = append(ids, id)
	}

	batch, err := b.StreamReadGroup(ctx, "metrics", "workers", "c1", ">", 3, 0)
	if err != nil || len(batch) != 3 {
		t.Fatalf("first StreamReadGroup = (%d entries, %v), want 3", len(batch), err)
	}
	if batch[0].ID != ids[0] || batch[0].Values["n"] != "0" {
		t.Fatalf("unexpected first entry: %+v", batch[0])
	}

	acked, err := b.StreamAck(ctx, "metrics", "workers", batch[0].ID, batch[1].ID, batch[2].ID)
	if err != nil || acked != 3 {
		t.Fatalf("StreamAck = (%d, %v), want 3", acked, err)
	}

	rest, err := b.StreamReadGroup(ctx, "metrics", "workers", "c1", ">", 10, 0)
	if err != nil || len(rest) != 2 {
		t.Fatalf("second StreamReadGroup = (%d entries, %v), want 2", len(rest), err)
	}
	if _, err := b.StreamAck(ctx, "metrics", "workers", rest[0].ID, rest[1].ID); err != nil {
		t.Fatalf("StreamAck rest: %v", err)
	}

	// Simulate a crashed consumer leaving an unacked entry, reclaimed by another consumer via StreamAutoClaim.
	crashedID, err := b.StreamAdd(ctx, "metrics", 1000, map[string]string{"n": "crashed"})
	if err != nil {
		t.Fatalf("StreamAdd crashed: %v", err)
	}
	pending, err := b.StreamReadGroup(ctx, "metrics", "workers", "dead-consumer", ">", 10, 0)
	if err != nil || len(pending) != 1 || pending[0].ID != crashedID {
		t.Fatalf("dead-consumer read = (%+v, %v)", pending, err)
	}
	// With a large minIdle nothing is claimed yet.
	early, _, err := b.StreamAutoClaim(ctx, "metrics", "workers", "live-consumer", time.Hour, "0-0", 10)
	if err != nil || len(early) != 0 {
		t.Fatalf("early StreamAutoClaim = (%+v, %v), want empty", early, err)
	}
	time.Sleep(15 * time.Millisecond)
	claimed, next, err := b.StreamAutoClaim(ctx, "metrics", "workers", "live-consumer", 5*time.Millisecond, "0-0", 10)
	if err != nil || len(claimed) != 1 || claimed[0].ID != crashedID || claimed[0].Values["n"] != "crashed" {
		t.Fatalf("StreamAutoClaim = (%+v, next=%q, err=%v)", claimed, next, err)
	}
	if _, err := b.StreamAck(ctx, "metrics", "workers", claimed[0].ID); err != nil {
		t.Fatalf("StreamAck claimed: %v", err)
	}

	if _, err := b.StreamTrimMaxLen(ctx, "metrics", 0); err != nil {
		t.Fatalf("StreamTrimMaxLen: %v", err)
	}
}

func TestBusStreamsBoundedAndDel(t *testing.T) {
	url := os.Getenv("IDEKUBE_TEST_VALKEY_URL")
	if url == "" {
		url = "valkey://127.0.0.1:6379/15"
	}
	ns := fmt.Sprintf("idekube_bounded_stream_test_%d", time.Now().UnixNano())
	b, err := Open(url, ns)
	if err != nil {
		t.Skipf("valkey unavailable: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := b.Client.Do(ctx, b.Client.B().Ping().Build()).Error(); err != nil {
		b.Close()
		t.Skipf("valkey unavailable: %v", err)
	}
	const stream = "bounded"
	t.Cleanup(func() {
		dctx, dcancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = b.Client.Do(dctx, b.Client.B().Del().Key(b.StreamKey(stream)).Build()).Error()
		dcancel()
		b.Close()
	})

	xlen := func() int64 {
		t.Helper()
		n, err := b.Client.Do(ctx, b.Client.B().Xlen().Key(b.StreamKey(stream)).Build()).AsInt64()
		if err != nil {
			t.Fatalf("XLEN: %v", err)
		}
		return n
	}

	var ids []string
	for i := range 3 {
		id, err := b.StreamAddBounded(ctx, stream, 3, map[string]string{
			"seq":   fmt.Sprint(i),
			"empty": "",
		})
		if err != nil || id == "" {
			t.Fatalf("StreamAddBounded %d = (%q, %v)", i, id, err)
		}
		ids = append(ids, id)
	}
	if got := xlen(); got != 3 {
		t.Fatalf("XLEN after 3 adds = %d, want 3", got)
	}

	// Stream is full: additional writes must return ErrStreamFull without
	// evicting any existing entry.
	if id, err := b.StreamAddBounded(ctx, stream, 3, map[string]string{"seq": "overflow"}); !errors.Is(err, ErrStreamFull) || id != "" {
		t.Fatalf("StreamAddBounded on full stream = (%q, %v), want (\"\", ErrStreamFull)", id, err)
	}
	if got := xlen(); got != 3 {
		t.Fatalf("XLEN after full rejection = %d, want 3", got)
	}

	// Empty StreamDel is a no-op; deleting one entry frees exactly one slot.
	if err := b.StreamDel(ctx, stream); err != nil {
		t.Fatalf("empty StreamDel: %v", err)
	}
	if got := xlen(); got != 3 {
		t.Fatalf("XLEN after empty StreamDel = %d, want 3", got)
	}
	if err := b.StreamDel(ctx, stream, ids[0]); err != nil {
		t.Fatalf("StreamDel(ids[0]): %v", err)
	}
	if got := xlen(); got != 2 {
		t.Fatalf("XLEN after deleting 1 entry = %d, want 2", got)
	}

	// Concurrent writers competing for the single remaining slot must obey the
	// cap atomically: exactly one succeeds and the rest receive ErrStreamFull.
	const racers = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	var winnerID string
	var successes, fullErrs int
	for i := range racers {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			id, err := b.StreamAddBounded(ctx, stream, 3, map[string]string{"seq": fmt.Sprintf("racer-%d", n)})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil && id != "":
				successes++
				winnerID = id
			case errors.Is(err, ErrStreamFull):
				fullErrs++
			default:
				t.Errorf("concurrent StreamAddBounded(%d) = (%q, %v)", n, id, err)
			}
		}(i)
	}
	wg.Wait()
	if successes != 1 || fullErrs != racers-1 {
		t.Fatalf("concurrent race = (%d successes, %d ErrStreamFull), want (1, %d)", successes, fullErrs, racers-1)
	}
	if got := xlen(); got != 3 {
		t.Fatalf("XLEN after concurrent race = %d, want 3", got)
	}

	// Verify both surviving original entries and the concurrent winner are intact.
	if err := b.StreamGroupCreate(ctx, stream, "g1", "0"); err != nil {
		t.Fatalf("StreamGroupCreate: %v", err)
	}
	entries, err := b.StreamReadGroup(ctx, stream, "g1", "c1", ">", 10, 0)
	if err != nil || len(entries) != 3 {
		t.Fatalf("StreamReadGroup = (%d entries, %v), want 3", len(entries), err)
	}
	emptyVal, hasEmpty := entries[0].Values["empty"]
	if entries[0].ID != ids[1] || entries[0].Values["seq"] != "1" || !hasEmpty || emptyVal != "" {
		t.Fatalf("entries[0] = %+v, want id=%s seq=1 empty=\"\"", entries[0], ids[1])
	}
	if entries[1].ID != ids[2] || entries[1].Values["seq"] != "2" {
		t.Fatalf("entries[1] = %+v, want id=%s seq=2", entries[1], ids[2])
	}
	if entries[2].ID != winnerID {
		t.Fatalf("entries[2].ID = %q, want %q", entries[2].ID, winnerID)
	}

	// Ack and delete all 3 entries so XLEN drops back to 0.
	delIDs := []string{entries[0].ID, entries[1].ID, entries[2].ID}
	if _, err := b.StreamAck(ctx, stream, "g1", delIDs...); err != nil {
		t.Fatalf("StreamAck: %v", err)
	}
	if err := b.StreamDel(ctx, stream, delIDs...); err != nil {
		t.Fatalf("StreamDel all: %v", err)
	}
	if got := xlen(); got != 0 {
		t.Fatalf("XLEN after StreamDel all = %d, want 0", got)
	}
	// Repeating StreamDel for already-deleted IDs is idempotent.
	if err := b.StreamDel(ctx, stream, delIDs[0]); err != nil {
		t.Fatalf("idempotent StreamDel: %v", err)
	}
	// Stream accepts new entries again after deletion.
	if id, err := b.StreamAddBounded(ctx, stream, 3, map[string]string{"seq": "after-del"}); err != nil || id == "" {
		t.Fatalf("StreamAddBounded after delete = (%q, %v)", id, err)
	}
	if got := xlen(); got != 1 {
		t.Fatalf("XLEN after post-delete add = %d, want 1", got)
	}
}
