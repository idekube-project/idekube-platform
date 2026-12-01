package audit

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	coreaudit "github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/migrations"
)

func openAuditModulePool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	admin, err := db.Open(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := admin.Ping(t.Context()); err != nil {
		admin.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	schema := "test_mod_audit_" + strings.ReplaceAll(uuid.NewString()[:12], "-", "")
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		admin.Close()
	})
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	q.Set("search_path", schema)
	parsed.RawQuery = q.Encode()
	pool, err := db.Open(t.Context(), parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	for _, name := range []string{
		"00001_core.sql",
		"00002_impersonators.sql",
		"00003_indexes.sql",
		"00004_job_priority.sql",
		"00005_audit_enrichment.sql",
	} {
		raw, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatalf("read migration %s: %v", name, err)
		}
		up, _, _ := strings.Cut(string(raw), "-- +goose Down")
		up = strings.TrimPrefix(up, "-- +goose Up")
		if _, err := pool.Exec(t.Context(), up); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	if _, err := pool.Exec(t.Context(), `
		CREATE TABLE team_members (
			team_id uuid NOT NULL,
			user_id uuid NOT NULL,
			role varchar(16) NOT NULL,
			PRIMARY KEY (team_id, user_id)
		);
	`); err != nil {
		t.Fatal(err)
	}
	return pool
}

func TestAuditIndexedFiltersAndTeamScopedIsolation(t *testing.T) {
	pool := openAuditModulePool(t)
	ctx := t.Context()

	st := settings.NewStore(pool, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	ev := events.New(nil)
	if err := ev.Declare("workspace", []string{"workspace.start", "workspace.stop"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := ev.Declare("system", []string{"system.settings"}, nil); err != nil {
		t.Fatal(err)
	}
	rec := coreaudit.New(ev)
	m := New(&module.Deps{Pool: pool, Settings: st, Events: ev, Audit: rec})
	authz.Declare(m.Permissions...)

	a := api.New(pool, st, apierr.NewErrors(), "test")
	m.Routes(a)

	teamA, teamB := uuid.New(), uuid.New()
	adminID, memberID, outsiderID, auditorID := uuid.New(), uuid.New(), uuid.New(), uuid.New()

	if _, err := pool.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id, role) VALUES
			($1, $2, 'admin'),
			($1, $3, 'member')
	`, teamA, adminID, memberID); err != nil {
		t.Fatal(err)
	}

	svc := authz.NewPrincipal(uuid.New(), "svc-lms", []string{authz.Default}, nil).WithToken("idk_svc", nil)
	svc.DelegatedSubject = true
	svc.ClientID = "lms"

	// Insert rows for teamA (2 rows with different subjects), teamB (1 row), and global/NULL team_id (1 row).
	if err := db.In(ctx, pool, func(tx *db.Tx) error {
		if err := rec.Record(coreaudit.WithTeam(ctx, teamA), tx, svc.WithDelegated("", "stu-1", "cs101"), "workspace.start", "ws-a1", nil); err != nil {
			return err
		}
		if err := rec.Record(coreaudit.WithTeam(ctx, teamA), tx, svc.WithDelegated("", "stu-2", "cs101"), "workspace.stop", "ws-a2", nil); err != nil {
			return err
		}
		if err := rec.Record(coreaudit.WithTeam(ctx, teamB), tx, svc.WithDelegated("", "stu-1", "math"), "workspace.start", "ws-b1", nil); err != nil {
			return err
		}
		return rec.Record(ctx, tx, nil, "system.settings", "global-sec", nil)
	}); err != nil {
		t.Fatal(err)
	}

	teamAdmin := authz.NewPrincipal(adminID, "tadmin", []string{authz.Default}, nil)
	teamMember := authz.NewPrincipal(memberID, "tmember", []string{authz.Default}, nil)
	outsider := authz.NewPrincipal(outsiderID, "outsider", []string{authz.Default}, nil)
	auditor := authz.NewPrincipal(auditorID, "auditor", []string{"aud"}, map[string][]string{"aud": {"audit:read"}})
	wrongScopeAdmin := teamAdmin.WithToken("idk_ws", []string{"workspaces:read"})
	teamScopeAdmin := teamAdmin.WithToken("idk_tm", []string{"teams:read"})

	a.Authenticate(func(_ context.Context, _ db.DBTX, tok string) (*authz.Principal, error) {
		switch tok {
		case "team-admin":
			return teamAdmin, nil
		case "team-member":
			return teamMember, nil
		case "outsider":
			return outsider, nil
		case "auditor":
			return auditor, nil
		case "wrong-scope":
			return wrongScopeAdmin, nil
		case "team-scope":
			return teamScopeAdmin, nil
		default:
			return nil, apierr.Unauthorized("invalid_token", "bad token")
		}
	})

	get := func(path, tok string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		a.Mux.ServeHTTP(w, r)
		return w
	}

	// Non-member receives 404 (hiding team existence); plain member receives 403; wrong token scope receives 403.
	if w := get("/v1/teams/"+teamA.String()+"/audit", "outsider"); w.Code != http.StatusNotFound {
		t.Fatalf("outsider status = %d, want 404: %s", w.Code, w.Body.String())
	}
	if w := get("/v1/teams/"+teamA.String()+"/audit", "team-member"); w.Code != http.StatusForbidden {
		t.Fatalf("team-member status = %d, want 403: %s", w.Code, w.Body.String())
	}
	if w := get("/v1/teams/"+teamA.String()+"/audit", "wrong-scope"); w.Code != http.StatusForbidden {
		t.Fatalf("wrong-scope status = %d, want 403: %s", w.Code, w.Body.String())
	}

	// Team admin (and teams:read scoped token) sees ONLY teamA rows — NEVER NULL team_id or teamB rows.
	for _, tok := range []string{"team-admin", "team-scope", "auditor"} {
		w := get("/v1/teams/"+teamA.String()+"/audit", tok)
		if w.Code != http.StatusOK {
			t.Fatalf("%s team audit status = %d: %s", tok, w.Code, w.Body.String())
		}
		var page api.Page[AuditLogOut]
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if page.Total != 2 || len(page.Items) != 2 {
			t.Fatalf("%s got total=%d len=%d, want 2: %+v", tok, page.Total, len(page.Items), page.Items)
		}
		for _, item := range page.Items {
			if item.TeamID == nil || *item.TeamID != teamA {
				t.Fatalf("%s leaked non-teamA row: %+v", tok, item)
			}
		}
	}

	// Team-scoped subject filter narrows further inside teamA only (must not return teamB's stu-1).
	w := get("/v1/teams/"+teamA.String()+"/audit?subject=stu-1", "team-admin")
	if w.Code != http.StatusOK {
		t.Fatalf("team subject filter status = %d", w.Code)
	}
	var filtered api.Page[AuditLogOut]
	if err := json.Unmarshal(w.Body.Bytes(), &filtered); err != nil {
		t.Fatal(err)
	}
	if filtered.Total != 1 || len(filtered.Items) != 1 || filtered.Items[0].Target != "ws-a1" || filtered.Items[0].EndUserSubject != "stu-1" {
		t.Fatalf("team subject filter got %+v, want single ws-a1 row", filtered)
	}

	// Global /v1/audit indexed filters: subject=stu-1 finds both teamA and teamB; target=ws-b1 finds teamB; team_id filters exact team.
	w = get("/v1/audit?subject=stu-1", "auditor")
	if w.Code != http.StatusOK {
		t.Fatalf("global subject filter status = %d", w.Code)
	}
	var bySubj api.Page[AuditLogOut]
	if err := json.Unmarshal(w.Body.Bytes(), &bySubj); err != nil {
		t.Fatal(err)
	}
	if bySubj.Total != 2 {
		t.Fatalf("global subject=stu-1 total = %d, want 2", bySubj.Total)
	}

	w = get("/v1/audit?target=ws-b1&team_id="+teamB.String(), "auditor")
	if w.Code != http.StatusOK {
		t.Fatalf("global target+team filter status = %d", w.Code)
	}
	var byTarget api.Page[AuditLogOut]
	if err := json.Unmarshal(w.Body.Bytes(), &byTarget); err != nil {
		t.Fatal(err)
	}
	if byTarget.Total != 1 || len(byTarget.Items) != 1 || byTarget.Items[0].Target != "ws-b1" {
		t.Fatalf("global target+team got %+v", byTarget)
	}
}
