package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/gateway"
)

const (
	// How many sidecars are configured at once, and how often every one is
	// looked at besides when something changed.
	pushers  = 16
	pushEach = time.Minute
)

// revisions are the current revisions of what sidecars serve, as the
// control plane last said.
type revisions struct {
	mu    sync.Mutex
	known map[string]int64
}

func newRevisions() *revisions {
	return &revisions{known: map[string]int64{}}
}

// update takes what the control plane said, which is every running
// workspace of the worker: one it no longer names is forgotten.
func (r *revisions) update(latest map[string]int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.known = latest
}

func (r *revisions) of(id string) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.known[id]
}

// Sidecars serves what workspaces ask of the agent. Their sidecars ask
// nothing: the agent configures them.
func (a *Agent) Sidecars() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/sidecar/blobs", a.sidecarBlob)
	mux.HandleFunc("GET /v1/transfers/{volume}/{object}", a.transferTarget)
	return mux
}

// transferTarget answers the job of a volume's transfer with where an
// object of it goes, in the body, as sidecarBlob does. The job holds the
// token whose digest its volume's claim holds.
func (a *Agent) transferTarget(w http.ResponseWriter, r *http.Request) {
	volume := r.PathValue("volume")
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	transfer, digest := a.Cluster.TransferDigest(volume)
	sum := sha256.Sum256([]byte(token))
	if token == "" || transfer == "" || transfer != r.URL.Query().Get("transfer") ||
		subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(digest)) != 1 {
		http.Error(w, "not the job of this transfer", http.StatusForbidden)
		return
	}
	conn := a.link()
	if conn == nil {
		http.Error(w, "the control plane is unreachable", http.StatusBadGateway)
		return
	}
	reply, err := conn.Call(r.Context(), &workerv1.Frame{Body: &workerv1.Frame_TransferTarget{TransferTarget: &workerv1.TransferTarget{
		Volume: volume, Transfer: transfer, Object: r.PathValue("object"),
	}}})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte(reply.GetBlobUrl().GetUrl()))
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

// isSidecarOf tells whether a request comes from the pod of a workspace with
// that workspace's token; a token that leaked is of no use elsewhere.
func (a *Agent) isSidecarOf(id, token, remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil || id == "" || token == "" {
		return false
	}
	if lookup, ok := a.Cluster.(interface {
		Route(id string) (gateway.Route, bool, error)
	}); ok {
		route, found, err := lookup.Route(id)
		return err == nil && found && route.Address == host && subtle.ConstantTimeCompare([]byte(route.AccessToken), []byte(token)) == 1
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

// configured is what the agent configured a sidecar with: the container
// and the revision it holds.
type configured struct {
	container string
	revision  int64
}

// pushToSidecars configures the sidecars of running workspaces as the
// control plane says, whenever one starts or what it serves changes, and
// every minute besides. A sidecar is asked what it holds before it is sent
// anything, so that a restarted agent sends only what changed.
func (a *Agent) pushToSidecars(ctx context.Context) {
	tick := time.NewTicker(pushEach)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.residecar:
		case <-tick.C:
		}
		if !a.leading.Load() {
			continue
		}
		targets, err := a.Cluster.Sidecars()
		if err != nil {
			continue
		}
		running := make(map[string]bool, len(targets))
		slots := make(chan struct{}, pushers)
		var wg sync.WaitGroup
		for _, target := range targets {
			running[target.Workspace] = true
			a.mu.Lock()
			done, ok := a.pushed[target.Workspace]
			a.mu.Unlock()
			if ok && done.container == target.Container && done.revision >= max(a.revisions.of(target.Workspace), 1) {
				continue
			}
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				if err := a.pushTo(ctx, target); err != nil && ctx.Err() == nil {
					a.Log.Warn("configuring a sidecar failed", "workspace", target.Workspace, "error", err)
				}
			})
		}
		wg.Wait()
		a.mu.Lock()
		for id := range a.pushed {
			if !running[id] {
				delete(a.pushed, id)
			}
		}
		a.mu.Unlock()
	}
}

// pushTo configures one sidecar, unless it holds what the control plane
// says already. In maintenance, a sidecar that holds anything keeps it: the
// state the control plane would send may be a restored database's.
func (a *Agent) pushTo(ctx context.Context, target worker.SidecarTarget) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	held, err := a.sidecarCall(ctx, target, http.MethodGet, "/revision", nil)
	if err != nil {
		return err
	}
	if held > 0 && (held >= a.revisions.of(target.Workspace) || a.Held() != "") {
		a.remember(target, held)
		return nil
	}
	cfg, err := a.fetchSidecar(ctx, target.Workspace, target.AccessToken)
	if err != nil {
		return err
	}
	raw, err := protojson.Marshal(cfg)
	if err != nil {
		return err
	}
	held, err = a.sidecarCall(ctx, target, http.MethodPut, "/config", raw)
	if err != nil {
		return err
	}
	a.remember(target, held)
	return nil
}

func (a *Agent) remember(target worker.SidecarTarget, revision int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pushed[target.Workspace] = configured{container: target.Container, revision: revision}
}

// sidecarCall makes a request of a sidecar's agent API, answered with the
// revision it holds.
func (a *Agent) sidecarCall(ctx context.Context, target worker.SidecarTarget, method, path string, body []byte) (int64, error) {
	request, err := http.NewRequestWithContext(ctx, method, "http://"+target.Address+"/agent/v1"+path, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	request.Header.Set("Authorization", "Bearer "+target.Token)
	response, err := a.sidecarHTTP.Do(request)
	if err != nil {
		return 0, err
	}
	defer func() { _ = response.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 1<<16))
	if response.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("the sidecar answered %s: %s", response.Status, strings.TrimSpace(string(raw)))
	}
	var held struct {
		Revision int64 `json:"revision"`
	}
	return held.Revision, json.Unmarshal(raw, &held)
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
