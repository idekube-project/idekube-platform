package sidecar

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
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

func TestGitCredentialsAreForTheUserAlone(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"ssh", "git"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	s := New(Options{Dir: dir, Log: slog.New(slog.DiscardHandler)})
	if err := s.apply(&workerv1.SidecarConfig{GitCredentials: "https://alice:t0ken@git.example.org\n"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "git", "credentials")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("got %v, %v", info, err)
	}
	if raw, _ := os.ReadFile(path); string(raw) != "https://alice:t0ken@git.example.org\n" {
		t.Errorf("got %q", raw)
	}
}
