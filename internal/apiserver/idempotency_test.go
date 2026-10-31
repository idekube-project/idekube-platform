package apiserver_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	apitestv1 "github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

func TestIdempotentReplayReturnsTheStoredResponse(t *testing.T) {
	e := newEnv(t).start()
	client := e.exampleClient()
	req := &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "renamed"}

	first, err := client.UpdateExample(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, "key-1"), req)
	if err != nil {
		t.Fatalf("first UpdateExample: %v", err)
	}
	replayed, err := client.UpdateExample(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, "key-1"), req)
	if err != nil {
		t.Fatalf("replayed UpdateExample: %v", err)
	}
	if !proto.Equal(first, replayed) {
		t.Errorf("replay = %v, want the stored %v", replayed, first)
	}
	if n := e.examples.executions.Load(); n != 1 {
		t.Errorf("handler ran %d times, want once", n)
	}
	audit, writes, _ := e.mem.snapshot()
	if len(writes) != 1 || len(audit) != 1 {
		t.Errorf("writes %v, audit %+v: want one write and one SUCCESS event; a replay is not audited", writes, audit)
	}

	status, body := doREST(t, e, "PATCH", "/api/v1/examples/ex-1", tokenAlice, `{"displayName":"renamed"}`, apiserver.HeaderIdempotencyKey, "key-1")
	if status != 200 || !strings.Contains(body, `"renamed"`) || e.examples.executions.Load() != 1 {
		t.Errorf("REST replay = %d %s after %d executions, want the stored response", status, body, e.examples.executions.Load())
	}
}

// INV-IAM-004 / AC-ADM-003: a principal that reuses its key for a different body or method is rejected.
func TestIdempotencyKeyReuseIsRejected(t *testing.T) {
	e := newEnv(t).start()
	client := e.exampleClient()
	if _, err := client.UpdateExample(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, "key-1"), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "a"}); err != nil {
		t.Fatalf("first UpdateExample: %v", err)
	}
	_, err := client.UpdateExample(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, "key-1"), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "b"})
	requireCode(t, err, connect.CodeAlreadyExists, apiserver.ReasonIdempotencyKeyReused)
	_, err = client.CreateExampleToken(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, "key-1"), &apitestv1.CreateExampleTokenRequest{Name: "a"})
	requireCode(t, err, connect.CodeAlreadyExists, apiserver.ReasonIdempotencyKeyReused)
	if n := e.examples.executions.Load(); n != 1 {
		t.Errorf("handler ran %d times, want once", n)
	}
	audit, writes, _ := e.mem.snapshot()
	if len(writes) != 1 || len(eventsWith(audit, observability.OutcomeFailure)) != 2 {
		t.Errorf("writes %v, audit %+v: want one write and a FAILURE event per rejected reuse", writes, audit)
	}
}

// INV-IAM-004 / AC-ADM-003: keys are scoped to the principal, so another principal's request with the same key gets a
// record of its own: it runs once and replays afterwards.
func TestIdempotencyKeysAreScopedToThePrincipal(t *testing.T) {
	e := newEnv(t).start()
	client := e.exampleClient()
	req := &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "a"}
	for _, token := range []string{tokenAlice, tokenBob, tokenBob} {
		if _, err := client.UpdateExample(callContext(t.Context(), token, apiserver.HeaderIdempotencyKey, "key-1"), req); err != nil {
			t.Fatalf("UpdateExample as %s: %v", token, err)
		}
	}
	if n := e.examples.executions.Load(); n != 2 {
		t.Errorf("handler ran %d times, want once for each principal", n)
	}
	e.mem.mu.Lock()
	defer e.mem.mu.Unlock()
	if len(e.mem.keys) != 2 {
		t.Errorf("records %v, want one per principal", e.mem.keys)
	}
}

// Secret fields are not part of the fingerprint: they are never stored, not even hashed.
func TestIdempotencyFingerprintIgnoresSecretFields(t *testing.T) {
	e := newEnv(t).start()
	client := e.exampleClient()
	for _, token := range []string{"first-secret", "second-secret"} {
		req := &apitestv1.UpdateExampleRequest{ExampleId: "ex-1", DisplayName: "a", AccessToken: token}
		if _, err := client.UpdateExample(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, "key-1"), req); err != nil {
			t.Fatalf("UpdateExample: %v", err)
		}
	}
	if n := e.examples.executions.Load(); n != 1 {
		t.Errorf("handler ran %d times, want once", n)
	}
}

// INV-IAM-004: a response that can carry a secret is never stored, so its replay fails instead of re-running.
func TestSecretResponsesAreNotStored(t *testing.T) {
	e := newEnv(t).start()
	client := e.exampleClient()
	req := &apitestv1.CreateExampleTokenRequest{Name: "ci"}
	first, err := client.CreateExampleToken(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, "key-1"), req)
	if err != nil {
		t.Fatalf("CreateExampleToken: %v", err)
	}
	if first.GetToken().GetValue() == "" {
		t.Fatal("the first response lost its secret")
	}
	_, err = client.CreateExampleToken(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, "key-1"), req)
	requireCode(t, err, connect.CodeFailedPrecondition, apiserver.ReasonIdempotencyResponseNotStored)
	if n := e.examples.executions.Load(); n != 1 {
		t.Errorf("handler ran %d times, want once", n)
	}
	e.mem.mu.Lock()
	stored := e.mem.keys[memKeyID{principal: users()[tokenAlice].ID, key: "key-1"}]
	e.mem.mu.Unlock()
	if !stored.completed || len(stored.response) != 0 {
		t.Errorf("stored record = %+v, want completed without a response", stored)
	}
}

// A client key never contains "/", which joins a batch RPC's key and an item ID into the item's key: a client key
// "k/item" would otherwise collide with item "item" of batch key "k".
func TestMalformedIdempotencyKey(t *testing.T) {
	e := newEnv(t).start()
	for name, key := range map[string]string{"too long": strings.Repeat("k", 256), "non-ASCII": "cl\u00e9", "space": "a key", "batch item separator": "key-1/01j9w00000000000000000ws"} {
		t.Run(name, func(t *testing.T) {
			_, err := e.exampleClient().UpdateExample(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, key), &apitestv1.UpdateExampleRequest{ExampleId: "ex-1"})
			requireCode(t, err, connect.CodeInvalidArgument, apiserver.ReasonInvalidArgument)
		})
	}
	if n := e.examples.executions.Load(); n != 0 {
		t.Errorf("handler ran %d times for malformed keys", n)
	}
}

func TestReadsIgnoreIdempotencyKey(t *testing.T) {
	e := newEnv(t).start()
	for range 2 {
		if _, err := e.exampleClient().GetExample(callContext(t.Context(), tokenAlice, apiserver.HeaderIdempotencyKey, "key-1"), &apitestv1.GetExampleRequest{ExampleId: "ex-1"}); err != nil {
			t.Fatalf("GetExample: %v", err)
		}
	}
	e.mem.mu.Lock()
	defer e.mem.mu.Unlock()
	if len(e.mem.keys) != 0 {
		t.Errorf("a read recorded idempotency keys %v", e.mem.keys)
	}
}
