package storage

import (
	"cmp"
	"context"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	workers "github.com/idekube-project/idekube-platform/backend/modules/worker"
)

func TestStorageMaintainPermissionsAndOverrides(t *testing.T) {
	t.Parallel()
	m := (&Volumes{}).Module()

	var names []string
	for _, p := range m.Permissions {
		names = append(names, p.Name)
	}
	for _, want := range []string{Read, Maintain, Manage} {
		if !slices.Contains(names, want) {
			t.Fatalf("missing permission %q in %v", want, names)
		}
	}

	op := m.Grants["operator"]
	if !slices.Contains(op, Read) || !slices.Contains(op, Maintain) {
		t.Fatalf("operator grants = %v, want %q and %q", op, Read, Maintain)
	}
	if slices.Contains(op, Manage) {
		t.Fatalf("operator grants must not include %q: %v", Manage, op)
	}

	adm := m.Grants["admin"]
	for _, want := range []string{Read, Maintain, Manage} {
		if !slices.Contains(adm, want) {
			t.Fatalf("admin grants = %v, missing %q", adm, want)
		}
	}

	principal := func(perms ...string) *authz.Principal {
		return authz.NewPrincipal(uuid.New(), "u", []string{"custom"}, map[string][]string{"custom": perms})
	}

	maintainOnly := principal(Maintain)
	if ov := readOverride(maintainOnly); ov.Read != Maintain || ov.Manage != Manage {
		t.Errorf("readOverride(maintain) = %+v, want Read=%q Manage=%q", ov, Maintain, Manage)
	}
	if ov := maintainOverride(maintainOnly); ov.Read != Read || ov.Manage != Maintain {
		t.Errorf("maintainOverride(maintain) = %+v, want Read=%q Manage=%q", ov, Read, Maintain)
	}

	manageOnly := principal(Manage)
	if ov := readOverride(manageOnly); ov.Read != Read || ov.Manage != Manage {
		t.Errorf("readOverride(manage) = %+v, want Read=%q Manage=%q", ov, Read, Manage)
	}
	if ov := maintainOverride(manageOnly); ov.Read != Read || ov.Manage != Manage {
		t.Errorf("maintainOverride(manage) = %+v, want Read=%q Manage=%q", ov, Read, Manage)
	}
}

func TestVolumeLoadsBypassCacheInActiveTx(t *testing.T) {
	if testing.Short() {
		t.Skip("extended test")
	}
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	schemaName := "vol_load_test_" + strings.ReplaceAll(uuid.NewString()[:12], "-", "")
	admin, err := db.Open(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := admin.Ping(t.Context()); err != nil {
		admin.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schemaName); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
		admin.Close()
	})
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	q.Set("search_path", schemaName)
	parsed.RawQuery = q.Encode()
	pool, err := db.Open(t.Context(), parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(t.Context(), `
		CREATE TABLE volumes (
			id varchar(16) PRIMARY KEY,
			worker_id uuid,
			size_mb bigint NOT NULL DEFAULT 0,
			archive varchar(16),
			phase varchar(16) NOT NULL DEFAULT 'ready',
			external_claim text NOT NULL DEFAULT '',
			deleted_at timestamptz
		)`); err != nil {
		t.Fatal(err)
	}

	workerID := uuid.New()
	v := &Volumes{
		d:       &module.Deps{Pool: pool},
		loadMap: map[uuid.UUID]workers.Load{workerID: {Count: 77}},
		loadAt:  time.Now(),
	}

	tx := db.Begin(pool)
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), `INSERT INTO volumes (id, worker_id) VALUES ('vol-uncommitted', $1)`, workerID); err != nil {
		t.Fatal(err)
	}

	got, err := v.loads(t.Context(), tx)
	if err != nil {
		t.Fatalf("loads(tx): %v", err)
	}
	if got[workerID].Count != 1 {
		t.Fatalf("loads(tx) = %+v, want Count=1", got[workerID])
	}

	// Shared cache must stay untouched by active tx reads.
	v.loadMu.Lock()
	cached := v.loadMap[workerID]
	v.loadMu.Unlock()
	if cached.Count != 77 {
		t.Fatalf("active tx mutated shared loadMap: %+v", cached)
	}

	tx.Rollback(t.Context())
	v.loadMu.Lock()
	v.loadAt = time.Time{}
	v.loadMu.Unlock()

	readTx := db.BeginRead(pool, pool)
	defer readTx.Rollback(t.Context())
	after, err := v.loads(t.Context(), readTx)
	if err != nil {
		t.Fatalf("loads(readTx): %v", err)
	}
	if after[workerID].Count != 0 {
		t.Fatalf("rolled-back volume leaked into non-tx loads: %+v", after[workerID])
	}
}
