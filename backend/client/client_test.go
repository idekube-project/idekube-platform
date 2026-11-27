package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestResolveWorkspaceAndWait(t *testing.T) {
	t.Parallel()
	teamID := uuid.New()
	var polls atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/workspaces/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if id != "ws123" {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "not_found", "message": "not found"})
			return
		}
		phase := "starting"
		if polls.Add(1) >= 2 {
			phase = "running"
		}
		_ = json.NewEncoder(w).Encode(Workspace{
			ID: "ws123", Name: "devbox", TeamID: teamID, TeamName: "alice", Personal: true,
			Desired: "running", Phase: phase,
		})
	})
	mux.HandleFunc("GET /v1/workspaces", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(Page[Workspace]{
			Items: []Workspace{{
				ID: "ws123", Name: "devbox", TeamID: teamID, TeamName: "alice", Personal: true,
				Desired: "running", Phase: "starting",
			}},
			Total: 1,
		})
	})

	c := NewInProcess(mux, "idk_test", "127.0.0.1", "test")
	ws, err := c.ResolveWorkspace(t.Context(), "devbox", "")
	if err != nil || ws.ID != "ws123" {
		t.Fatalf("ResolveWorkspace = (%+v, %v)", ws, err)
	}
	ready, err := c.WaitWorkspace(t.Context(), ws.ID, "running")
	if err != nil || ready.Phase != "running" {
		t.Fatalf("WaitWorkspace = (%+v, %v)", ready, err)
	}
}

func TestSidecarReadFileTruncationAndTokenReuse(t *testing.T) {
	t.Parallel()
	var tokenMints atomic.Int32
	sidecarSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(gatewayTokenHdr) != "ws-jwt" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Query().Get("path") {
		case "/home/empty.txt":
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		case "/home/big.txt":
			http.ServeContent(w, r, "big.txt", time.Now(), strings.NewReader("0123456789abcdef"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(sidecarSrv.Close)

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/workspaces/ws1/token" {
			tokenMints.Add(1)
			_ = json.NewEncoder(w).Encode(WorkspaceToken{
				Token:     "ws-jwt",
				URL:       sidecarSrv.URL,
				ExpiresAt: time.Now().Add(15 * time.Minute),
			})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(apiSrv.Close)

	c := New(apiSrv.URL, "idk_secret")
	sc := c.Sidecar("ws1")

	empty, trunc, err := sc.ReadFile(t.Context(), "/home/empty.txt", 10)
	if err != nil || trunc || len(empty) != 0 {
		t.Fatalf("empty file: data=%q trunc=%v err=%v", empty, trunc, err)
	}
	part, trunc, err := sc.ReadFile(t.Context(), "/home/big.txt", 10)
	if err != nil || !trunc || string(part) != "0123456789" {
		t.Fatalf("big file: data=%q trunc=%v err=%v", part, trunc, err)
	}
	if tokenMints.Load() != 1 {
		t.Fatalf("expected cached workspace token reuse, got %d mints", tokenMints.Load())
	}
}

func TestResumeWorkerAndResumeWorkerTo(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	var seenBodies []string

	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/workers/{id}/resume", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != id.String() {
			http.NotFound(w, r)
			return
		}
		var raw map[string]any
		if r.ContentLength != 0 {
			if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		state := "active"
		if raw == nil {
			seenBodies = append(seenBodies, "<empty>")
		} else {
			encoded, _ := json.Marshal(raw)
			seenBodies = append(seenBodies, string(encoded))
			if s, ok := raw["state"].(string); ok {
				state = s
			}
		}
		_ = json.NewEncoder(w).Encode(Worker{ID: id, Name: "remote", State: state})
	})

	c := NewInProcess(mux, "idk_test", "127.0.0.1", "test")

	w1, err := c.ResumeWorker(t.Context(), id)
	if err != nil || w1.State != "active" {
		t.Fatalf("ResumeWorker = (%+v, %v)", w1, err)
	}
	w2, err := c.ResumeWorkerTo(t.Context(), id, "cordoned")
	if err != nil || w2.State != "cordoned" {
		t.Fatalf("ResumeWorkerTo(cordoned) = (%+v, %v)", w2, err)
	}
	w3, err := c.ResumeWorkerTo(t.Context(), id, "active")
	if err != nil || w3.State != "active" {
		t.Fatalf("ResumeWorkerTo(active) = (%+v, %v)", w3, err)
	}
	want := []string{"<empty>", `{"state":"cordoned"}`, `{"state":"active"}`}
	if strings.Join(seenBodies, "|") != strings.Join(want, "|") {
		t.Fatalf("seen bodies = %v, want %v", seenBodies, want)
	}
}

func TestGrantTeamCreditsWithExpiryAndLedger(t *testing.T) {
	t.Parallel()
	teamID := uuid.New()
	exp := time.Date(2026, 6, 8, 12, 0, 0, 0, time.UTC)
	rem := 7.5

	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/teams/{id}/credits", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if body["expires_in"] != "7d" {
			t.Errorf("expires_in = %v, want 7d", body["expires_in"])
		}
		_ = json.NewEncoder(w).Encode(TeamDetail{
			Team: Team{ID: teamID, Name: "alpha"},
			Credit: TeamCredit{
				Balance:         10,
				ExpiringCredits: 10,
				NextExpiresAt:   &exp,
				State:           "ok",
			},
		})
	})
	mux.HandleFunc("GET /v1/teams/{id}/ledger", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(Page[LedgerEntry]{
			Items: []LedgerEntry{{
				ID: 1, Kind: "grant", Credits: 10, Note: "promo", ActorName: "admin",
				ExpiresAt: &exp, Remaining: &rem,
			}},
			Total: 1,
		})
	})

	c := NewInProcess(mux, "idk_test", "127.0.0.1", "test")
	detail, err := c.GrantTeamCreditsWithExpiry(t.Context(), teamID, 10, "promo", CreditExpiry{ExpiresIn: "7d"})
	if err != nil {
		t.Fatalf("GrantTeamCreditsWithExpiry: %v", err)
	}
	if detail.Credit.ExpiringCredits != 10 || detail.Credit.NextExpiresAt == nil || !detail.Credit.NextExpiresAt.Equal(exp) {
		t.Fatalf("unexpected credit summary: %+v", detail.Credit)
	}
	page, err := c.ListTeamLedger(t.Context(), teamID, ListOptions{Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("ListTeamLedger = (%+v, %v)", page, err)
	}
	if page.Items[0].ExpiresAt == nil || !page.Items[0].ExpiresAt.Equal(exp) || page.Items[0].Remaining == nil || *page.Items[0].Remaining != rem {
		t.Fatalf("unexpected ledger entry: %+v", page.Items[0])
	}
}

func TestNewInProcessDisablesSidecarRedirects(t *testing.T) {
	t.Parallel()
	var internalHits atomic.Int32
	internalTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		internalHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(internalTarget.Close)

	sidecarSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internalTarget.URL+"/secret", http.StatusFound)
	}))
	t.Cleanup(sidecarSrv.Close)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/workspaces/ws1/token", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(WorkspaceToken{
			Token:     "ws-jwt",
			URL:       sidecarSrv.URL,
			ExpiresAt: time.Now().Add(15 * time.Minute),
		})
	})

	c := NewInProcess(mux, "idk_test", "127.0.0.1", "mcp-test")
	_, err := c.Sidecar("ws1").ListFiles(t.Context(), "/")
	if err == nil {
		t.Fatal("expected redirect response to fail rather than follow")
	}
	if internalHits.Load() != 0 {
		t.Fatalf("redirect target received %d requests, want 0", internalHits.Load())
	}
}
