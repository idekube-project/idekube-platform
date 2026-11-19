package sidecar

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestASidecarFollowsANewerControlPlane(t *testing.T) {
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"revision":"7","env":{"A":"1"},"addedLater":[{"id":"x"}]}`))
	}))
	t.Cleanup(agent.Close)
	cfg, err := New(Options{AgentURL: agent.URL, Workspace: "w", Token: "t"}).fetch(t.Context(), "")
	if err != nil || cfg.Revision != 7 || cfg.Env["A"] != "1" {
		t.Fatalf("got %v, %v", cfg, err)
	}
}
