package tests

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPlugins_AnalysisCountsWhatPeopleDo(t *testing.T) {
	extended(t)
	e := setup(t)
	admin := e.admin()
	expect(t, e.turn("analysis", true).status, http.StatusOK)
	alice := e.alice()
	e.login("alice", "alice-password")
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	e.work()
	e.exec("UPDATE workspaces SET last_active_at = now() WHERE id = $1", id)
	e.run("analysis.sample")
	// Once per step, however often the job runs.
	e.run("analysis.sample")

	summary := e.GET("/v1/analysis/summary", admin)
	expect(t, summary.status, http.StatusOK, summary.body)
	// Alice, and the administrator who signed in to turn it on.
	expect(t, num(summary.get("active_users")), 2)
	expect(t, num(summary.get("workspaces")), 1)
	days := summary.get("days").([]any)
	expect(t, len(days), 30)
	today := days[len(days)-1].(map[string]any)
	expect(t, num(today["logins"]) >= 2, true)
	expect(t, num(today["starts"]), 1)
	expect(t, num(today["running_minutes"]), 5)
	expect(t, num(today["active_minutes"]), 5)
	expect(t, num(summary.get("templates", 0, "running_minutes")), 5)
	expect(t, e.GET("/v1/analysis/summary", alice).status, http.StatusForbidden)
	expect(t, e.GET("/v1/analysis/summary?since=2020-01-01&until=2026-01-01", admin).status, http.StatusUnprocessableEntity)

	read := func(query string) string {
		request, _ := http.NewRequestWithContext(e.ctx, http.MethodGet, e.server.URL+"/v1/analysis/export"+query, nil)
		request.Header.Set("Authorization", admin["Authorization"])
		response, err := e.client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = response.Body.Close() }()
		raw, _ := io.ReadAll(response.Body)
		return string(raw)
	}
	pseudonymous := read("")
	expect(t, strings.HasPrefix(pseudonymous, "day,person,logins,starts,workspaces,running_minutes,active_minutes\n"), true, pseudonymous)
	expect(t, strings.Contains(pseudonymous, "alice") || strings.Contains(pseudonymous, "admin"), false, pseudonymous)
	expect(t, strings.Contains(pseudonymous, ",2,1,1,5,5\n"), true, pseudonymous)
	expect(t, strings.Contains(read("?pseudonymous=false"), ",alice,2,1,1,5,5\n"), true)
}
