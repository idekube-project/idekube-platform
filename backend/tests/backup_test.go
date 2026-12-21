package tests

import (
	"bytes"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/backend/modules/backup"
)

// counts is how many rows each table of an installation holds.
func counts(e *env) map[string]int64 {
	e.t.Helper()
	rows, err := e.app.Deps.Pool.Query(e.ctx, `SELECT tablename FROM pg_tables WHERE schemaname = current_schema() AND tablename NOT LIKE 'goose%'`)
	if err != nil {
		e.t.Fatal(err)
	}
	var names []string
	for rows.Next() {
		var name string
		_ = rows.Scan(&name)
		names = append(names, name)
	}
	rows.Close()
	out := map[string]int64{}
	for _, name := range names {
		var n int64
		e.scan(&n, `SELECT count(*) FROM "`+name+`"`)
		out[name] = n
	}
	return out
}

func TestOps_BackupRestoresAnotherInstallation(t *testing.T) {
	from := setup(t)
	alice := from.alice()
	from.workspace(alice, from.template(), nil)
	from.reconcile()
	from.POST("/v1/teams", alice, map[string]any{"name": "lab"})
	from.exec("INSERT INTO backup_runs(name) VALUES ('backups/test.zst')")
	var taken bytes.Buffer
	m, err := backup.Take(from.ctx, from.app.Deps.Pool, &taken)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, m.Format, backup.Format)

	want := counts(from)
	t.Run("into another", func(t *testing.T) {
		restoreInto(t, taken.Bytes(), want)
	})
}

func restoreInto(t *testing.T, taken []byte, want map[string]int64) {
	to := setup(t)
	before := counts(to)
	if _, err := backup.Restore(to.ctx, to.app.Deps.Pool, bytes.NewReader(taken)); err != nil {
		t.Fatal(err)
	}
	var restoredRuns int
	to.scan(&restoredRuns, "SELECT count(*) FROM backup_runs WHERE status = 'done' AND finished_at IS NOT NULL")
	expect(t, restoredRuns, 1)
	got := counts(to)
	for table, n := range want {
		if got[table] != n {
			t.Errorf("%s: %d rows, want %d (had %d)", table, got[table], n, before[table])
		}
	}
	// Signed in to the restored one with what it held, and identities go on.
	restored := to.login("alice", "alice-password")
	expect(t, to.GET("/v1/teams?q=lab", restored).get("items", 0, "name"), any("lab"))
	expect(t, to.POST("/v1/teams", restored, map[string]any{"name": "next"}).status, http.StatusCreated)

	// A backup of another schema is refused, and nothing changes.
	to.exec("INSERT INTO goose_team (version_id, is_applied) VALUES (999, true)")
	_, err := backup.Restore(to.ctx, to.app.Deps.Pool, bytes.NewReader(taken))
	expect(t, err, backup.ErrVersions)
}

func TestOps_BackupsTakenKeptAndHandedOut(t *testing.T) {
	e := setup(t)
	admin := e.admin()
	expect(t, e.POST("/v1/backups", admin, nil).get("code"), any("object_storage_unset"))
	// Without an object store, the schedule takes none and fails nothing.
	e.run("backup.take")
	expect(t, num(e.GET("/v1/backups", admin).get("total")), 0)
	e.bucket()
	// Both invocations must target the same slot even across a minute boundary.
	slot := time.Now().UTC().Format("15:04")
	expect(t, e.PATCH("/v1/settings/backup", admin, map[string]any{"schedule_preset": "custom", "schedule": slot, "timezone": "UTC"}).status, http.StatusOK)
	e.run("backup.take")
	expect(t, num(e.GET("/v1/backups", admin).get("total")), 1)
	e.run("backup.take")
	expect(t, num(e.GET("/v1/backups", admin).get("total")), 1)
	preview := e.GET("/v1/backups/schedule/preview?count=3", admin)
	expect(t, preview.status, http.StatusOK, preview.body)
	expect(t, preview.get("enabled"), any(true))
	expect(t, preview.get("schedule"), any(slot))
	e.exec("DELETE FROM backup_runs")
	expect(t, e.PATCH("/v1/settings/backup", admin, map[string]any{
		"schedule_preset": "daily",
		"retention": map[string]any{
			"keep_last": 1, "keep_hourly": 0, "keep_daily": 0,
			"keep_weekly": 0, "keep_monthly": 0, "keep_yearly": 0,
		},
	}).status, http.StatusOK)
	for range 2 {
		expect(t, e.POST("/v1/backups", admin, nil).status, http.StatusCreated)
		e.work()
	}
	runs := e.GET("/v1/backups", admin)
	expect(t, num(runs.get("total")), 2)
	expect(t, runs.get("items", 0, "status"), any("done"), runs.body)
	expect(t, runs.get("items", 1, "status"), any("pruned"))
	latest := num(runs.get("items", 0, "id"))
	// Downloading a backup requires step-up confirmation and records a backup.download audit entry.
	unconfirmed := e.GET("/v1/backups/"+strconv.FormatInt(latest, 10)+"/download", admin)
	expect(t, unconfirmed.status, http.StatusForbidden, unconfirmed.body)
	expect(t, unconfirmed.get("code"), any("reauth_required"))
	e.confirm(admin, "admin-password")
	link := e.GET("/v1/backups/"+strconv.FormatInt(latest, 10)+"/download", admin)
	expect(t, link.status, http.StatusOK, link.body)
	expect(t, num(e.GET("/v1/audit?action=backup.download", admin).get("total")), 1)
	request, _ := http.NewRequestWithContext(e.ctx, http.MethodGet, link.get("url").(string), nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	expect(t, response.StatusCode, http.StatusOK)
	expect(t, e.GET("/v1/backups", e.alice()).status, http.StatusForbidden)
}
