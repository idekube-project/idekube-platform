package agent

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// hold is how long a sidecar's request waits for a change before it is
// answered that nothing changed.
const hold = 55 * time.Second

// revisions are the current revisions of what sidecars serve, as the control
// plane last said; a change wakes every request that waits.
type revisions struct {
	mu      sync.Mutex
	known   map[string]int64
	changed chan struct{}
}

func newRevisions() *revisions {
	return &revisions{known: map[string]int64{}, changed: make(chan struct{})}
}

func (r *revisions) update(latest map[string]int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, revision := range latest {
		r.known[id] = revision
	}
	close(r.changed)
	r.changed = make(chan struct{})
}

// newer reports whether the revision of a workspace is past after, and
// what to wait on until it may be.
func (r *revisions) newer(id string, after int64) (bool, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.known[id] > after, r.changed
}

// Sidecars serves the sidecars of the worker's workspaces. A sidecar proves
// which workspace it belongs to with the workspace's access token, from the
// address of the workspace's pod.
func (a *Agent) Sidecars() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/sidecar/config", a.sidecarConfig)
	mux.HandleFunc("GET /v1/sidecar/blobs", a.sidecarBlob)
	return mux
}

// sidecarBlob answers with where a workspace reads a blob it fetches. The
// URL comes in the body rather than as a redirect, which would carry the
// workspace's token to the object store.
func (a *Agent) sidecarBlob(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("workspace")
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !a.isSidecarOf(id, token, r.RemoteAddr) {
		http.Error(w, "not a pod of this workspace", http.StatusForbidden)
		return
	}
	conn := a.link()
	if conn == nil {
		http.Error(w, "the control plane is unreachable", http.StatusBadGateway)
		return
	}
	reply, err := conn.Call(r.Context(), &workerv1.Frame{Body: &workerv1.Frame_Blob{Blob: &workerv1.Blob{
		Workspace: id, AccessToken: token, Blob: r.URL.Query().Get("blob"),
	}}})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte(reply.GetBlobUrl().GetUrl()))
}

func (a *Agent) sidecarConfig(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("workspace")
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !a.isSidecarOf(id, token, r.RemoteAddr) {
		http.Error(w, "not the sidecar of this workspace", http.StatusForbidden)
		return
	}
	if after, err := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64); err == nil {
		wait := time.NewTimer(hold)
		defer wait.Stop()
		for {
			// In maintenance a running sidecar keeps what it has: the state it
			// would follow may be a restored database's, older than its own.
			newer, changed := a.revisions.newer(id, after)
			if newer && a.Held() == "" {
				break
			}
			select {
			case <-changed:
				continue
			case <-wait.C:
				w.WriteHeader(http.StatusNotModified)
				return
			case <-r.Context().Done():
				return
			}
		}
	}
	cfg, err := a.fetchSidecar(r.Context(), id, token)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	raw, err := protojson.Marshal(cfg)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}

// isSidecarOf tells whether a request comes from the pod of a workspace with
// that workspace's token; a token that leaked is of no use elsewhere.
func (a *Agent) isSidecarOf(id, token, remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil || id == "" || token == "" {
		return false
	}
	routes, err := a.Cluster.Routes()
	if err != nil {
		return false
	}
	for _, route := range routes {
		if route.ID == id {
			return route.Address == host && subtle.ConstantTimeCompare([]byte(route.AccessToken), []byte(token)) == 1
		}
	}
	return false
}

func (a *Agent) fetchSidecar(ctx context.Context, id, token string) (*workerv1.SidecarConfig, error) {
	conn := a.link()
	if conn == nil {
		return nil, errors.New("the control plane is unreachable")
	}
	reply, err := conn.Call(ctx, &workerv1.Frame{Body: &workerv1.Frame_Sidecar{Sidecar: &workerv1.Sidecar{
		Workspace: id, AccessToken: token,
	}}})
	if err != nil {
		return nil, err
	}
	cfg := reply.GetSidecarConfig()
	if cfg == nil {
		return nil, errors.New("the control plane answered without a configuration")
	}
	return cfg, nil
}
