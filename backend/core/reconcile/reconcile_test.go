package reconcile

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	otelcodes "go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
)

func TestBatchDefaultAndConfigurableConcurrency(t *testing.T) {
	if Batch != 64 {
		t.Fatalf("Batch = %d, want 64", Batch)
	}
	r := &Reconciler{Table: "workspaces", Kind: "workspace"}
	if got := r.slots(); got != 64 {
		t.Fatalf("default slots() = %d, want 64", got)
	}
	limit := 96
	r.SetConcurrency(func() int { return limit })
	if got := r.slots(); got != 96 {
		t.Fatalf("configured slots() = %d, want 96", got)
	}
	limit = 0
	if got := r.slots(); got != 64 {
		t.Fatalf("non-positive Concurrency fallback = %d, want 64", got)
	}
	r.SetConcurrency(nil)
	if got := r.slots(); got != 64 {
		t.Fatalf("nil Concurrency fallback = %d, want 64", got)
	}
}

func TestBusyRetryShortJitterVsGeneralBackoff(t *testing.T) {
	r := &Reconciler{}
	busyErrors := []error{
		link.ErrBusy,
		fmt.Errorf("wrapped: %w", link.ErrBusy),
		link.RemoteError{Code: workerv1.ErrorCode_ERROR_CODE_BUSY, Message: "too many requests at once"},
	}
	for _, err := range busyErrors {
		for range 50 {
			d := r.retryDelay(5, 0, err)
			if d < busyRetryMin || d > busyRetryMax {
				t.Fatalf("retryDelay(%T) = %v, want within [%v, %v]", err, d, busyRetryMin, busyRetryMax)
			}
		}
	}

	// Non-busy errors retain exponential backoff and RetryAfter floor.
	if d := r.retryDelay(0, 0, errors.New("boom")); d != 5*time.Second {
		t.Fatalf("general failure 1 delay = %v, want 5s", d)
	}
	if d := r.retryDelay(2, 0, errors.New("boom")); d != 20*time.Second {
		t.Fatalf("general failure 3 delay = %v, want 20s", d)
	}
	if d := r.retryDelay(0, 30, errors.New("boom")); d != 30*time.Second {
		t.Fatalf("RetryAfter delay = %v, want 30s", d)
	}
}

func TestClaimQueryIncludesPartialIndexPredicate(t *testing.T) {
	q := claimQuery("workspaces")
	if !strings.Contains(q, "AND (lease_until IS NOT NULL OR reconcile_at IS NOT NULL)") {
		t.Fatalf("claimQuery missing partial-index predicate guard:\n%s", q)
	}
	if !strings.Contains(q, "ORDER BY coalesce(lease_until, reconcile_at)") {
		t.Fatalf("claimQuery missing coalesce order clause:\n%s", q)
	}
}

func TestRenewAndReleaseQueriesRequireActiveLease(t *testing.T) {
	if q := renewQuery("workspaces"); !strings.Contains(q, `AND "workspaces".lease_until IS NOT NULL`) {
		t.Fatalf("renewQuery missing active-lease guard:\n%s", q)
	}
	if q := releaseQuery("workspaces"); !strings.Contains(q, `AND "workspaces".lease_until IS NOT NULL`) {
		t.Fatalf("releaseQuery missing active-lease guard:\n%s", q)
	}
}

func TestTokensSortsByIDWithoutMutatingInput(t *testing.T) {
	in := []*Claimed{
		{ID: "ws-c", Claims: 3},
		{ID: "ws-a", Claims: 1},
		{ID: "ws-b", Claims: 2},
	}
	ids, claims := tokens(in)
	if !slices.Equal(ids, []string{"ws-a", "ws-b", "ws-c"}) {
		t.Fatalf("ids = %v, want [ws-a ws-b ws-c]", ids)
	}
	if !slices.Equal(claims, []int32{1, 2, 3}) {
		t.Fatalf("claims = %v, want [1 2 3]", claims)
	}
	if in[0].ID != "ws-c" || in[1].ID != "ws-a" || in[2].ID != "ws-b" {
		t.Fatalf("tokens mutated caller slice: %+v", in)
	}
}

func TestDoCreatesOTelSpanAndRecordsError(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() {
		otel.SetTracerProvider(prev)
		_ = tp.Shutdown(context.Background())
	})

	var sawValidSpan bool
	r := &Reconciler{
		Table: "workspaces",
		Kind:  "workspace",
		Handle: func(ctx context.Context, row Claimed) (Outcome, error) {
			sawValidSpan = trace.SpanFromContext(ctx).SpanContext().IsValid()
			if row.ID == "ws-fail" {
				return Outcome{}, errors.New("apply failed")
			}
			return Outcome{Phase: "running"}, nil
		},
	}

	if err := r.Do(t.Context(), &Claimed{ID: "ws-ok", Generation: 3, Phase: "starting"}); err != nil {
		t.Fatalf("Do(ws-ok): %v", err)
	}
	if !sawValidSpan {
		t.Fatal("handler context did not carry an active OTel span")
	}
	if err := r.Do(t.Context(), &Claimed{ID: "ws-fail", Generation: 4, Phase: "starting"}); err == nil {
		t.Fatal("expected error for ws-fail")
	}

	spans := recorder.Ended()
	if len(spans) != 2 {
		t.Fatalf("ended spans = %d, want 2", len(spans))
	}
	if spans[0].Name() != "reconcile.workspace" || spans[0].Status().Code != otelcodes.Unset {
		t.Fatalf("span[0] = (%q, %v), want (reconcile.workspace, Unset)", spans[0].Name(), spans[0].Status())
	}
	if spans[1].Name() != "reconcile.workspace" || spans[1].Status().Code != otelcodes.Error {
		t.Fatalf("span[1] = (%q, %v), want (reconcile.workspace, Error)", spans[1].Name(), spans[1].Status())
	}
}
