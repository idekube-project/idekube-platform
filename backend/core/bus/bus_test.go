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
	if err := nilBus.StreamGroupCreate(ctx, "events", "g1", "0"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamGroupCreate on nil bus = %v, want ErrUnavailable", err)
	}
	if _, err := nilBus.StreamReadGroup(ctx, "events", "g1", "c1", ">", 10, 0); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamReadGroup on nil bus = %v, want ErrUnavailable", err)
	}
	if _, err := nilBus.StreamAck(ctx, "events", "g1", "1-0"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamAck on nil bus = %v, want ErrUnavailable", err)
	}
	if _, _, err := nilBus.StreamAutoClaim(ctx, "events", "g1", "c1", time.Second, "0-0", 10); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamAutoClaim on nil bus = %v, want ErrUnavailable", err)
	}
	if _, err := nilBus.StreamTrimMaxLen(ctx, "events", 10); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("StreamTrimMaxLen on nil bus = %v, want ErrUnavailable", err)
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
