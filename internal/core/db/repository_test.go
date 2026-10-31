package db

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

type call struct {
	kind string
	sql  string
	args []any
	tx   Tx
}

type recorder struct {
	calls []call
}

type fakeTx struct {
	rec      *recorder
	readOnly bool
}

func (f *fakeTx) Exec(_ context.Context, sql string, args ...any) (int64, error) {
	f.rec.calls = append(f.rec.calls, call{kind: "exec", sql: sql, args: args, tx: f})
	return 1, nil
}

func (f *fakeTx) Query(_ context.Context, sql string, args ...any) (Rows, error) {
	f.rec.calls = append(f.rec.calls, call{kind: "query", sql: sql, args: args, tx: f})
	return nil, nil
}

func (f *fakeTx) QueryRow(_ context.Context, sql string, args ...any) Row {
	if sql == readOnlyCheckSQL {
		f.rec.calls = append(f.rec.calls, call{kind: "accessMode", sql: sql, tx: f})
		return boolRow{value: f.readOnly}
	}
	f.rec.calls = append(f.rec.calls, call{kind: "queryRow", sql: sql, args: args, tx: f})
	return errRow{}
}

type boolRow struct {
	value bool
}

func (r boolRow) Scan(dest ...any) error {
	*dest[0].(*bool) = r.value
	return nil
}

type fakeHook struct {
	rec *recorder
	err error
}

func (h *fakeHook) OnGlobalScope(_ context.Context, tx Tx, reason string, actor Actor) error {
	h.rec.calls = append(h.rec.calls, call{kind: "audit", sql: reason, args: []any{actor}, tx: tx})
	return h.err
}

type fakeRunner struct{}

func (fakeRunner) InTx(context.Context, TxOptions, func(context.Context, Tx) error) error { return nil }

type customScope struct{}

func (customScope) Predicate(string) Fragment { return Fragment{SQL: "TRUE"} }

func operatorActor() Actor { return Actor{Type: ActorOperator, ID: "alice@host"} }

func newTestRepository(t *testing.T, hookErr error) (Repository, *fakeTx, *recorder) {
	t.Helper()
	rec := &recorder{}
	repo, err := NewRepository(fakeRunner{}, &fakeHook{rec: rec, err: hookErr})
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}
	return repo, &fakeTx{rec: rec}, rec
}

func TestRepositoryExpandsScopeMarkers(t *testing.T) {
	tests := []struct {
		name     string
		scope    TenantScope
		sql      string
		args     []any
		wantSQL  string
		wantArgs []any
	}{
		{
			name:     "team scope after caller arguments",
			scope:    TeamScope("t1"),
			sql:      "SELECT id FROM widgets w WHERE w.phase = $1 AND {scope:w.team_id} ORDER BY id LIMIT $2",
			args:     []any{"RUNNING", 10},
			wantSQL:  "SELECT id FROM widgets w WHERE w.phase = $1 AND (w.team_id = $3) ORDER BY id LIMIT $2",
			wantArgs: []any{"RUNNING", 10, "t1"},
		},
		{
			name:     "subtree scope",
			scope:    SubtreeScope([]string{"t1", "t2"}),
			sql:      "UPDATE widgets SET name = $1 WHERE {scope:team_id}",
			args:     []any{"n"},
			wantSQL:  "UPDATE widgets SET name = $1 WHERE (team_id = ANY($2))",
			wantArgs: []any{"n", []string{"t1", "t2"}},
		},
		{
			name:     "global scope",
			scope:    GlobalScope("support ticket 42", operatorActor()),
			sql:      "SELECT count(*) FROM widgets WHERE {scope:team_id}",
			wantSQL:  "SELECT count(*) FROM widgets WHERE (TRUE)",
			wantArgs: nil,
		},
		{
			name:     "one marker per tenant table",
			scope:    TeamScope("t1"),
			sql:      "SELECT 1 FROM a WHERE {scope:a.team_id} UNION ALL SELECT 1 FROM b WHERE {scope:b.team_id} AND b.x = $1",
			args:     []any{5},
			wantSQL:  "SELECT 1 FROM a WHERE (a.team_id = $2) UNION ALL SELECT 1 FROM b WHERE (b.team_id = $3) AND b.x = $1",
			wantArgs: []any{5, "t1", "t1"},
		},
		{
			name:     "markers in strings and comments are text",
			scope:    TeamScope("t1"),
			sql:      "SELECT '{scope:x}' FROM widgets WHERE {scope:team_id} -- {scope:y}",
			wantSQL:  "SELECT '{scope:x}' FROM widgets WHERE (team_id = $1) -- {scope:y}",
			wantArgs: []any{"t1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, tx, rec := newTestRepository(t, nil)
			if _, err := repo.Exec(context.Background(), tx, tt.scope, tt.sql, tt.args...); err != nil {
				t.Fatalf("Exec: %v", err)
			}
			last := rec.calls[len(rec.calls)-1]
			if last.kind != "exec" || last.sql != tt.wantSQL || !reflect.DeepEqual(last.args, tt.wantArgs) {
				t.Fatalf("executed %s %q %#v, want %q %#v", last.kind, last.sql, last.args, tt.wantSQL, tt.wantArgs)
			}
		})
	}
}

// INV-TEN-008, INV-OBS-001 (AC-NFR-ISO-001): GlobalScope is audited in the caller's transaction before the query.
func TestRepositoryAuditsGlobalScopeBeforeTheQuery(t *testing.T) {
	ctx := context.Background()
	repo, tx, rec := newTestRepository(t, nil)
	scope := GlobalScope("platform-admin lists all teams", operatorActor())
	if _, err := repo.Query(ctx, tx, scope, "SELECT id FROM widgets WHERE {scope:team_id}"); err != nil {
		t.Fatalf("Query: %v", err)
	}
	if err := repo.QueryRow(ctx, tx, scope, "SELECT id FROM widgets WHERE {scope:team_id}").Scan(); err != nil {
		t.Fatalf("QueryRow: %v", err)
	}
	var kinds []string
	for _, c := range rec.calls {
		kinds = append(kinds, c.kind)
		if c.tx != tx {
			t.Fatalf("%s ran on %p, want the caller's transaction %p", c.kind, c.tx, tx)
		}
	}
	if got := strings.Join(kinds, ","); got != "accessMode,audit,query,accessMode,audit,queryRow" {
		t.Fatalf("call order %s, want every query preceded by the access mode check and its audit", got)
	}
	if rec.calls[1].sql != "platform-admin lists all teams" || rec.calls[1].args[0] != operatorActor() {
		t.Fatalf("audit got reason %q actor %v", rec.calls[1].sql, rec.calls[1].args[0])
	}
}

// INV-OBS-001: a failing audit hook fails the query (fail-closed).
func TestRepositoryAuditFailureAbortsTheQuery(t *testing.T) {
	hookErr := errors.New("audit sink down")
	repo, tx, rec := newTestRepository(t, hookErr)
	scope := GlobalScope("export", Actor{Type: ActorSystem, ID: "system"})
	_, err := repo.Exec(context.Background(), tx, scope, "DELETE FROM widgets WHERE {scope:team_id}")
	if !errors.Is(err, hookErr) {
		t.Fatalf("Exec error = %v, want the hook error", err)
	}
	err = repo.QueryRow(context.Background(), tx, scope, "SELECT 1 FROM widgets WHERE {scope:team_id}").Scan()
	if !errors.Is(err, hookErr) {
		t.Fatalf("QueryRow error = %v, want the hook error", err)
	}
	for _, c := range rec.calls {
		if c.kind != "audit" && c.kind != "accessMode" {
			t.Fatalf("statement %q ran although the audit failed", c.sql)
		}
	}
}

// INV-OBS-001: GlobalScope in a read-only transaction fails before its audit or the statement runs; other scopes need
// no read-write transaction.
func TestRepositoryRejectsGlobalScopeInAReadOnlyTransaction(t *testing.T) {
	ctx := context.Background()
	repo, tx, rec := newTestRepository(t, nil)
	tx.readOnly = true
	if _, err := repo.Exec(ctx, tx, GlobalScope("export", Actor{Type: ActorSystem, ID: "system"}), "SELECT 1 FROM widgets WHERE {scope:team_id}"); err == nil ||
		!strings.Contains(err.Error(), "read-only transaction") {
		t.Fatalf("Exec = %v, want a read-only transaction error", err)
	}
	if len(rec.calls) != 1 || rec.calls[0].kind != "accessMode" {
		t.Fatalf("calls %+v, want only the access mode check", rec.calls)
	}
	rec.calls = nil
	if _, err := repo.Exec(ctx, tx, TeamScope("t1"), "SELECT 1 FROM widgets WHERE {scope:team_id}"); err != nil {
		t.Fatalf("TeamScope in a read-only transaction: %v", err)
	}
	if len(rec.calls) != 1 || rec.calls[0].kind != "exec" {
		t.Fatalf("calls %+v, want only the statement", rec.calls)
	}
}

// INV-TEN-008: no tenant query runs without a valid scope built by db, and every scoped statement applies it.
func TestRepositoryRejectsInvalidScopesAndStatements(t *testing.T) {
	tests := []struct {
		name  string
		scope TenantScope
		sql   string
		args  []any
	}{
		{"nil scope", nil, "SELECT 1 FROM widgets WHERE {scope:team_id}", nil},
		{"global scope without reason", GlobalScope("", operatorActor()), "SELECT 1 FROM widgets WHERE {scope:team_id}", nil},
		{"global scope with unknown actor type", GlobalScope("r", Actor{Type: "ROBOT", ID: "x"}), "SELECT 1 FROM widgets WHERE {scope:team_id}", nil},
		{"global scope without actor ID", GlobalScope("r", Actor{Type: ActorUser}), "SELECT 1 FROM widgets WHERE {scope:team_id}", nil},
		{"empty team", TeamScope(""), "SELECT 1 FROM widgets WHERE {scope:team_id}", nil},
		{"empty subtree", SubtreeScope(nil), "SELECT 1 FROM widgets WHERE {scope:team_id}", nil},
		{"subtree with empty team", SubtreeScope([]string{"t1", ""}), "SELECT 1 FROM widgets WHERE {scope:team_id}", nil},
		{"scope not built by db", customScope{}, "SELECT 1 FROM widgets WHERE {scope:team_id}", nil},
		{"statement without marker", TeamScope("t1"), "SELECT 1 FROM widgets WHERE team_id = $1", []any{"t1"}},
		{"placeholder beyond caller arguments", TeamScope("t1"), "SELECT 1 FROM widgets WHERE x = $2 AND {scope:team_id}", []any{"a"}},
		{"malformed marker", TeamScope("t1"), "SELECT 1 FROM widgets WHERE {scope:team id}", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, tx, rec := newTestRepository(t, nil)
			if _, err := repo.Exec(context.Background(), tx, tt.scope, tt.sql, tt.args...); err == nil {
				t.Fatalf("Exec succeeded")
			}
			if len(rec.calls) != 0 {
				t.Fatalf("calls %v, want none", rec.calls)
			}
		})
	}
}

func TestRepositoryRequiresConstruction(t *testing.T) {
	if _, err := NewRepository(nil, &fakeHook{rec: &recorder{}}); err == nil {
		t.Fatal("NewRepository accepted a nil TxRunner")
	}
	if _, err := NewRepository(fakeRunner{}, nil); err == nil {
		t.Fatal("NewRepository accepted a nil ScopeAuditHook")
	}
	var zero Repository
	if _, err := zero.Exec(context.Background(), &fakeTx{rec: &recorder{}}, TeamScope("t1"), "SELECT 1 WHERE {scope:team_id}"); err == nil {
		t.Fatal("zero Repository ran a statement")
	}
	if err := zero.InTx(context.Background(), TxOptions{}, nil); err == nil {
		t.Fatal("zero Repository opened a transaction")
	}
}

func TestScopePredicates(t *testing.T) {
	tests := []struct {
		scope TenantScope
		want  Fragment
	}{
		{TeamScope("t1"), Fragment{SQL: "w.team_id = $1", Args: []any{"t1"}}},
		{SubtreeScope([]string{"t1", "t2"}), Fragment{SQL: "w.team_id = ANY($1)", Args: []any{[]string{"t1", "t2"}}}},
		{GlobalScope("reason", operatorActor()), Fragment{SQL: "TRUE"}},
		{GlobalScope("", operatorActor()), Fragment{SQL: "FALSE"}},
	}
	for _, tt := range tests {
		got := tt.scope.Predicate("w.team_id")
		if got.SQL != tt.want.SQL || !reflect.DeepEqual(got.Args, tt.want.Args) {
			t.Errorf("%#v.Predicate = %+v, want %+v", tt.scope, got, tt.want)
		}
	}
	ids := []string{"t1"}
	scope := SubtreeScope(ids)
	ids[0] = "changed"
	if got := scope.Predicate("team_id").Args[0].([]string)[0]; got != "t1" {
		t.Fatalf("SubtreeScope aliased the caller's slice: %s", got)
	}
}
