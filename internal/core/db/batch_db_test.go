package db_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/db/dbtest"
)

func newBatchRunner(t *testing.T, runner db.TxRunner) db.BatchRunner {
	t.Helper()
	b, err := db.NewBatchRunner(runner)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// batchCommand writes one row per item and returns the outcome its script gives that item.
type batchCommand struct {
	mu     sync.Mutex
	script map[string]func() (db.BatchItemOutcome, string, error)
	calls  []string
}

func (c *batchCommand) run(ctx context.Context, tx db.Tx, itemID string) (db.BatchItemOutcome, string, error) {
	c.mu.Lock()
	c.calls = append(c.calls, itemID)
	step := c.script[itemID]
	c.mu.Unlock()
	if _, err := tx.Exec(ctx, "INSERT INTO batch_items (id, txid) VALUES ($1, pg_current_xact_id()) ON CONFLICT (id) DO NOTHING", itemID); err != nil {
		return "", "", err
	}
	if step == nil {
		return db.BatchSucceeded, "", nil
	}
	return step()
}

func (c *batchCommand) called() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.calls
	c.calls = nil
	return out
}

func outcome(o db.BatchItemOutcome, reason string, err error) func() (db.BatchItemOutcome, string, error) {
	return func() (db.BatchItemOutcome, string, error) { return o, reason, err }
}

// One transaction per item, partial success, and per-item outcomes; a failed item with an error leaves no writes.
func TestBatchRunsEachItemInItsOwnTransaction(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	mustExec(t, pool, "CREATE TABLE batch_items (id text PRIMARY KEY, txid xid8 NOT NULL)")
	cmd := &batchCommand{script: map[string]func() (db.BatchItemOutcome, string, error){
		"b": outcome(db.BatchSkipped, "WORKSPACE_ALREADY_STOPPED", nil),
		"c": outcome(db.BatchFailed, "WORKSPACE_BUSY", errors.New("lock timeout")),
		"d": outcome(db.BatchFailed, "WORKSPACE_NOT_STOPPED", nil),
	}}
	results, err := newBatchRunner(t, pool).Run(context.Background(), "", "", []string{"a", "b", "c", "d"}, cmd.run)
	if err != nil {
		t.Fatal(err)
	}
	want := []db.BatchItemResult{
		{ItemID: "a", Outcome: db.BatchSucceeded},
		{ItemID: "b", Outcome: db.BatchSkipped, Reason: "WORKSPACE_ALREADY_STOPPED"},
		{ItemID: "c", Outcome: db.BatchFailed, Reason: "WORKSPACE_BUSY"},
		{ItemID: "d", Outcome: db.BatchFailed, Reason: "WORKSPACE_NOT_STOPPED"},
	}
	if !reflect.DeepEqual(results, want) {
		t.Fatalf("results = %+v, want %+v", results, want)
	}
	if got := queryString(t, pool, "SELECT string_agg(id, ',' ORDER BY id) || ' ' || count(DISTINCT txid) FROM batch_items"); got != "a,b,d 3" {
		t.Fatalf("committed items and distinct transactions = %s, want a,b,d in 3 transactions", got)
	}
}

func TestBatchStopLeavesTheRestNotRun(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	mustExec(t, pool, "CREATE TABLE batch_items (id text PRIMARY KEY, txid xid8 NOT NULL)")
	cmd := &batchCommand{script: map[string]func() (db.BatchItemOutcome, string, error){
		"3": outcome("", "", db.ErrBatchStop),
	}}
	results, err := newBatchRunner(t, pool).Run(context.Background(), "", "", []string{"1", "2", "3", "4"}, cmd.run)
	if err != nil {
		t.Fatal(err)
	}
	want := []db.BatchItemResult{
		{ItemID: "1", Outcome: db.BatchSucceeded}, {ItemID: "2", Outcome: db.BatchSucceeded},
		{ItemID: "3", Outcome: db.BatchNotRun}, {ItemID: "4", Outcome: db.BatchNotRun},
	}
	if !reflect.DeepEqual(results, want) {
		t.Fatalf("results = %+v, want %+v", results, want)
	}
	if got := queryString(t, pool, "SELECT string_agg(id, ',' ORDER BY id) FROM batch_items"); got != "1,2" {
		t.Fatalf("committed items = %s, want 1,2", got)
	}
	if got := cmd.called(); !reflect.DeepEqual(got, []string{"1", "2", "3"}) {
		t.Fatalf("command ran for %v", got)
	}
}

// Batch admin RPCs: a replay under the same Idempotency-Key returns recorded results without rerunning them,
// and runs what earlier attempts left NOT_RUN or failed without recording.
func TestBatchReplayUnderTheSameKey(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	mustExec(t, pool, "CREATE TABLE batch_items (id text PRIMARY KEY, txid xid8 NOT NULL)")
	runner := newBatchRunner(t, pool)
	store := newIdempotencyStore(t)
	if r := begin(pool, store, "key-1", "admin", "/idekube.workspace.v1.WorkspaceAdminService/ArchiveShardWorkspaces", []byte("h"), nil); r.err != nil {
		t.Fatal(r.err)
	}
	items := []string{"w1", "w2", "w3", "w4"}
	cmd := &batchCommand{script: map[string]func() (db.BatchItemOutcome, string, error){
		"w2": outcome(db.BatchSkipped, "WORKSPACE_ALREADY_ARCHIVED", nil),
		"w3": outcome(db.BatchFailed, "WORKSPACE_BUSY", errors.New("lock timeout")),
		"w4": outcome("", "", db.ErrBatchStop),
	}}
	first, err := runner.Run(context.Background(), "key-1", "admin", items, cmd.run)
	if err != nil {
		t.Fatal(err)
	}
	if got := cmd.called(); !reflect.DeepEqual(got, items) {
		t.Fatalf("first run called %v", got)
	}

	cmd.script = nil
	second, err := runner.Run(context.Background(), "key-1", "admin", items, cmd.run)
	if err != nil {
		t.Fatal(err)
	}
	if got := cmd.called(); !reflect.DeepEqual(got, []string{"w3", "w4"}) {
		t.Fatalf("replay called %v, want only the unrecorded w3 and w4", got)
	}
	want := []db.BatchItemResult{
		first[0], first[1], {ItemID: "w3", Outcome: db.BatchSucceeded}, {ItemID: "w4", Outcome: db.BatchSucceeded},
	}
	if !reflect.DeepEqual(second, want) || first[1].Reason != "WORKSPACE_ALREADY_ARCHIVED" {
		t.Fatalf("replay = %+v, want %+v (first run %+v)", second, want, first)
	}
	third, err := runner.Run(context.Background(), "key-1", "admin", items, cmd.run)
	if err != nil || !reflect.DeepEqual(third, second) || len(cmd.called()) != 0 {
		t.Fatalf("third run = %+v, %v; want the recorded results without running anything", third, err)
	}
	// The key is the admin's: another principal sending it has no record to replay.
	if results, err := runner.Run(context.Background(), "key-1", "intruder", items, cmd.run); !errors.Is(err, db.ErrNotFound) || len(results) != 0 || len(cmd.called()) != 0 {
		t.Fatalf("another principal's run under key-1 = %+v, %v; want ErrNotFound without results", results, err)
	}
	if got := queryString(t, pool, "SELECT string_agg(key, ',' ORDER BY key) FROM idempotency_keys WHERE key LIKE 'key-1/%'"); got != "key-1/w1,key-1/w2,key-1/w3,key-1/w4" {
		t.Fatalf("item records = %s", got)
	}
	if got := queryString(t, pool, "SELECT count(DISTINCT expires_at)::text FROM idempotency_keys"); got != "1" {
		t.Fatalf("item records expire at %s distinct times, want with their parent", got)
	}
}

func TestBatchRejectsMisuse(t *testing.T) {
	pool := dbtest.Open(t, dbtest.SessionConfig())
	mustExec(t, pool, "CREATE TABLE batch_items (id text PRIMARY KEY, txid xid8 NOT NULL)")
	runner := newBatchRunner(t, pool)
	ctx := context.Background()
	ok := (&batchCommand{}).run

	if _, err := runner.Run(ctx, "never-begun", "admin", []string{"a"}, ok); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("Run with an unknown key = %v, want ErrNotFound", err)
	}
	if _, err := runner.Run(ctx, "never-begun", "", []string{"a"}, ok); err == nil {
		t.Error("Run accepted an idempotency key without a principal")
	}
	for _, items := range [][]string{{"a", "a"}, {""}} {
		if _, err := runner.Run(ctx, "", "", items, ok); err == nil {
			t.Errorf("Run accepted items %q", items)
		}
	}
	if _, err := runner.Run(ctx, "", "", []string{"a"}, nil); err == nil {
		t.Error("Run accepted a nil function")
	}
	boom := errors.New("boom")
	for name, step := range map[string]func() (db.BatchItemOutcome, string, error){
		"unexpected error":         outcome(db.BatchSucceeded, "", boom),
		"error without a reason":   outcome(db.BatchFailed, "", boom),
		"unknown outcome":          outcome("DONE", "", nil),
		"NOT_RUN from the item":    outcome(db.BatchNotRun, "", nil),
		"skipped without a reason": outcome(db.BatchSkipped, "", nil),
	} {
		cmd := &batchCommand{script: map[string]func() (db.BatchItemOutcome, string, error){"y": step}}
		results, err := runner.Run(ctx, "", "", []string{"x" + name, "y", "z"}, cmd.run)
		want := []db.BatchItemResult{{ItemID: "x" + name, Outcome: db.BatchSucceeded}, {ItemID: "y", Outcome: db.BatchNotRun}, {ItemID: "z", Outcome: db.BatchNotRun}}
		if err == nil || !reflect.DeepEqual(results, want) {
			t.Errorf("%s: Run = %+v, %v; want an error with y and z NOT_RUN", name, results, err)
		}
		if name == "unexpected error" && !errors.Is(err, boom) {
			t.Errorf("%s: error %v does not wrap the item's error", name, err)
		}
	}
	if got := queryString(t, pool, "SELECT count(*)::text FROM batch_items WHERE id IN ('y', 'z')"); got != "0" {
		t.Fatalf("%s rows written for failed items, want 0", got)
	}
}
