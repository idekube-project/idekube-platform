package service

import (
	"testing"
	"time"
)

func TestRetryBackoffDoublesUpToTheCap(t *testing.T) {
	interval := 300 * time.Millisecond
	previous := time.Duration(0)
	for failures := 1; failures <= 64; failures++ {
		backoff := retryBackoff(interval, failures)
		switch {
		case backoff > retryBackoffCap:
			t.Fatalf("backoff after %d failures = %s, above the cap %s", failures, backoff, retryBackoffCap)
		case failures == 1 && backoff != interval:
			t.Fatalf("first backoff = %s, want the interval %s", backoff, interval)
		case failures > 1 && backoff != min(2*previous, retryBackoffCap):
			t.Fatalf("backoff after %d failures = %s, want double %s up to the cap", failures, backoff, previous)
		}
		previous = backoff
	}
	if previous != retryBackoffCap {
		t.Fatalf("backoff settles at %s, want the cap %s", previous, retryBackoffCap)
	}
	if got := retryBackoff(2*retryBackoffCap, 1); got != retryBackoffCap {
		t.Fatalf("backoff with an interval above the cap = %s", got)
	}
}
