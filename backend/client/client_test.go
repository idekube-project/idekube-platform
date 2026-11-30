package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/outbound"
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

func TestNewInProcessBlocksPrivateSidecarTargets(t *testing.T) {
	t.Parallel()
	var sidecarHits atomic.Int32
	loopbackSidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sidecarHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(loopbackSidecar.Close)

	for _, tc := range []struct {
		name         string
		targetURL    string
		wantNotPub   bool
		wantErrSubst string
	}{
		{name: "loopback", targetURL: loopbackSidecar.URL, wantNotPub: true},
		{name: "metadata", targetURL: "http://169.254.169.254", wantNotPub: true},
		{name: "rfc1918", targetURL: "http://10.0.0.1:8080", wantNotPub: true},
		{name: "file_scheme", targetURL: "file:///etc/passwd", wantErrSubst: "invalid workspace sidecar URL"},
		{name: "inprocess_host_loopback", targetURL: "http://idekube.local", wantErrSubst: "invalid workspace sidecar URL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("POST /v1/workspaces/ws1/token", func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(WorkspaceToken{
					Token:     "ws-jwt",
					URL:       tc.targetURL,
					ExpiresAt: time.Now().Add(15 * time.Minute),
				})
			})
			c := NewInProcess(mux, "idk_test", "127.0.0.1", "mcp-test")
			_, err := c.Sidecar("ws1").ListFiles(t.Context(), "/")
			if err == nil {
				t.Fatalf("expected error targeting %q", tc.targetURL)
			}
			if tc.wantNotPub && !errors.Is(err, outbound.ErrNotPublic) {
				t.Fatalf("error = %v, want outbound.ErrNotPublic", err)
			}
			if tc.wantErrSubst != "" && !strings.Contains(err.Error(), tc.wantErrSubst) {
				t.Fatalf("error = %v, want substring %q", err, tc.wantErrSubst)
			}
		})
	}
	if sidecarHits.Load() != 0 {
		t.Fatalf("loopback sidecar received %d requests, want 0", sidecarHits.Load())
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
	// Swap fallback transport to loopback-capable client strictly to verify NoRedirect
	// policy independently of the public-only dialer guard.
	ht := c.HTTP.Transport.(handlerTransport)
	ht.fallback = sidecarSrv.Client().Transport
	c.HTTP.Transport = ht

	_, err := c.Sidecar("ws1").ListFiles(t.Context(), "/")
	if err == nil {
		t.Fatal("expected redirect response to fail rather than follow")
	}
	if internalHits.Load() != 0 {
		t.Fatalf("redirect target received %d requests, want 0", internalHits.Load())
	}
}

func TestResolveWorkspaceAndVolumePaginatePast200FuzzyMatches(t *testing.T) {
	t.Parallel()
	teamA := uuid.New()
	teamB := uuid.New()

	// Build 250 workspaces matching fuzzy q="dev": exact "dev" in teamA at index 0,
	// 248 fuzzy matches in between, and exact "dev" in teamB at index 249 (page 2).
	allWS := make([]Workspace, 0, 250)
	allWS = append(allWS, Workspace{ID: "ws000", Name: "dev", TeamID: teamA, TeamName: "team-a"})
	for i := 1; i <= 248; i++ {
		allWS = append(allWS, Workspace{ID: fmt.Sprintf("ws%03d", i), Name: fmt.Sprintf("dev-extra-%03d", i), TeamID: teamA, TeamName: "team-a"})
	}
	allWS = append(allWS, Workspace{ID: "ws249", Name: "dev", TeamID: teamB, TeamName: "team-b"})

	// Same setup for volumes: exact "data" in teamA at index 0 and teamB at index 249.
	allVols := make([]Volume, 0, 250)
	allVols = append(allVols, Volume{ID: "vol000", Name: "data", TeamID: teamA, TeamName: "team-a"})
	for i := 1; i <= 248; i++ {
		allVols = append(allVols, Volume{ID: fmt.Sprintf("vol%03d", i), Name: fmt.Sprintf("data-extra-%03d", i), TeamID: teamA, TeamName: "team-a"})
	}
	allVols = append(allVols, Volume{ID: "vol249", Name: "data", TeamID: teamB, TeamName: "team-b"})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/workspaces/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": "not_found", "message": "not found"})
	})
	mux.HandleFunc("GET /v1/workspaces", func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if limit <= 0 {
			limit = 50
		}
		start := min(max(offset, 0), len(allWS))
		end := min(start+limit, len(allWS))
		_ = json.NewEncoder(w).Encode(Page[Workspace]{Items: allWS[start:end], Total: int64(len(allWS))})
	})
	mux.HandleFunc("GET /v1/volumes/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": "not_found", "message": "not found"})
	})
	mux.HandleFunc("GET /v1/volumes", func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if limit <= 0 {
			limit = 50
		}
		start := min(max(offset, 0), len(allVols))
		end := min(start+limit, len(allVols))
		_ = json.NewEncoder(w).Encode(Page[Volume]{Items: allVols[start:end], Total: int64(len(allVols))})
	})

	c := NewInProcess(mux, "idk_test", "127.0.0.1", "test")

	if _, err := c.ResolveWorkspace(t.Context(), "dev", ""); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("ResolveWorkspace across 250 fuzzy results = %v, want ambiguity error", err)
	}
	if _, err := c.ResolveVolume(t.Context(), "data", ""); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("ResolveVolume across 250 fuzzy results = %v, want ambiguity error", err)
	}

	// Overlapping duplicate IDs across shifting pages must not trigger false ambiguity.
	dupMux := http.NewServeMux()
	dupMux.HandleFunc("GET /v1/workspaces/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": "not_found", "message": "not found"})
	})
	dupMux.HandleFunc("GET /v1/workspaces", func(w http.ResponseWriter, r *http.Request) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if offset == 0 {
			items := make([]Workspace, 200)
			for i := range items {
				items[i] = Workspace{ID: fmt.Sprintf("other%03d", i), Name: fmt.Sprintf("solo-%03d", i), TeamID: teamA, TeamName: "team-a"}
			}
			items[199] = Workspace{ID: "ws-unique", Name: "solo", TeamID: teamA, TeamName: "team-a"}
			_ = json.NewEncoder(w).Encode(Page[Workspace]{Items: items, Total: 201})
			return
		}
		// Page 2 repeats ws-unique due to concurrent insert shifting offsets.
		_ = json.NewEncoder(w).Encode(Page[Workspace]{
			Items: []Workspace{{ID: "ws-unique", Name: "solo", TeamID: teamA, TeamName: "team-a"}},
			Total: 201,
		})
	})
	dupClient := NewInProcess(dupMux, "idk_test", "127.0.0.1", "test")
	gotWS, err := dupClient.ResolveWorkspace(t.Context(), "solo", "")
	if err != nil || gotWS.ID != "ws-unique" {
		t.Fatalf("ResolveWorkspace with shifted duplicate page = (%+v, %v), want ws-unique", gotWS, err)
	}
}

func TestSidecarClientBoundsJSONResponseDecoding(t *testing.T) {
	t.Parallel()
	oversized := `{"name":"t1","log":"` + strings.Repeat("x", maxSidecarJSONBytes+64) + `"}`
	sidecarSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.idekube/api/files":
			_, _ = w.Write([]byte(`{"path":"` + strings.Repeat("a", maxSidecarJSONBytes+64) + `","entries":[]}`))
		case "/.idekube/api/tasks":
			_, _ = w.Write([]byte(`[{"name":"` + strings.Repeat("b", maxSidecarJSONBytes+64) + `","state":"running"}]`))
		case "/.idekube/api/tasks/t1/log":
			_, _ = w.Write([]byte(oversized))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(sidecarSrv.Close)

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(WorkspaceToken{
			Token:     "ws-jwt",
			URL:       sidecarSrv.URL,
			ExpiresAt: time.Now().Add(15 * time.Minute),
		})
	}))
	t.Cleanup(apiSrv.Close)

	sc := New(apiSrv.URL, "idk_secret").Sidecar("ws1")
	if _, err := sc.ListFiles(t.Context(), "/"); err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("ListFiles oversized response = %v, want size limit error", err)
	}
	if _, err := sc.ListTasks(t.Context()); err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("ListTasks oversized response = %v, want size limit error", err)
	}
	if _, err := sc.GetTaskLog(t.Context(), "t1", 0); err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("GetTaskLog oversized response = %v, want size limit error", err)
	}
}

func TestAtomicWorkspaceUpdateAndTemplateCreatePayload(t *testing.T) {
	t.Parallel()
	var wsPatch map[string]any
	var tmplCreate map[string]any
	tmplID := uuid.New()

	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /v1/workspaces/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&wsPatch); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(Workspace{ID: r.PathValue("id"), Name: "updated"})
	})
	mux.HandleFunc("POST /v1/templates", func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&tmplCreate); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(Template{ID: tmplID, Name: "lab", Open: &Revision{Number: 1, Status: "pending"}})
	})

	c := NewInProcess(mux, "idk_test", "127.0.0.1", "test")
	name := "updated"
	mounts := []Mount{{VolumeID: "vol1", MountPath: "/data", SubPath: "a/b", ReadOnly: true}}
	if _, err := c.UpdateWorkspace(t.Context(), "ws1", WorkspaceUpdate{Name: &name, Mounts: &mounts}); err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}
	if _, ok := wsPatch["mounts"]; !ok {
		t.Fatalf("PATCH payload missing mounts: %v", wsPatch)
	}

	gotTmpl, err := c.CreateTemplate(t.Context(), TemplateCreate{Source: "name: lab\nimage: nginx\n", Submit: true})
	if err != nil {
		t.Fatalf("CreateTemplate: %v", err)
	}
	if gotTmpl.Open == nil || gotTmpl.Open.Status != "pending" {
		t.Fatalf("CreateTemplate returned open=%+v, want pending", gotTmpl.Open)
	}
	if sub, _ := tmplCreate["submit"].(bool); !sub {
		t.Fatalf("POST /v1/templates payload missing submit=true: %v", tmplCreate)
	}
}
