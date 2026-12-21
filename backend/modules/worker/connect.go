package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/safe"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/text"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/worker/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/link"
)

const (
	// Bus topic: a worker changed, so its sessions look at it again now.
	topic = "workers"
	// RevisionsTopic is published when sidecar revisions may have changed,
	// waking sessions to tell their agents now.
	RevisionsTopic = "worker.revisions"
	heartbeat      = 30 * time.Second
	// Fallback poll for revised sidecar configurations in case a bus hint is lost.
	revisionsEach = 30 * time.Second
	// Adaptive debounce windows for session.tellCh so revision nudge bursts
	// coalesce into bounded DB reads while keeping latency <= tellDebounceMax.
	tellDebounceQuiet = 250 * time.Millisecond
	tellDebounceMax   = time.Second
)

func (w *Workers) tellQuietWindow() time.Duration {
	if w != nil && w.tellQuiet > 0 {
		return w.tellQuiet
	}
	return tellDebounceQuiet
}

func (w *Workers) tellMaxWindow() time.Duration {
	if w != nil && w.tellMax > 0 {
		return w.tellMax
	}
	return tellDebounceMax
}

type snapshotPhase uint8

const (
	snapshotPending snapshotPhase = iota
	snapshotValidated
	snapshotFenced
)

// session is one agent's link to this replica.
type session struct {
	workers *Workers
	conn    *link.Conn
	worker  uuid.UUID
	name    string
	// This link, among those of the agent's instance: a newer one replaces it.
	id       uuid.UUID
	instance string
	digest   []byte
	check    chan struct{}
	tellNow  chan struct{}
	tellCh   chan struct{}
	log      *slog.Logger
	mu       sync.Mutex
	greeted  bool
	// What the agent was last told of the worker and the installation.
	sent *workerv1.Configure
	// Whether this agent advertised sidecar.mtls.v1, and the cached client cert
	// delivered in Configure until it nears expiry or the worker CA rotates.
	mtls             bool
	features         []worker.Feature
	agentTLS         *workerv1.SidecarAgentTLS
	agentTLSExpires  time.Time
	agentTLSCABundle string
	// When this link was accepted, and when the worker was last resumed as
	// the agent was told; a resume of before the link is not told again.
	since, resumed time.Time
	// Whether the agent says it holds its cluster as it is, and whether the
	// worker is in maintenance as the database has it: either holds it here.
	agentHold  MaintenanceHold
	workerHeld bool
	removed    atomic.Bool
	detach     func()
	setHeld    func(bool)
	configMu   sync.Mutex
	// What the agent was last told, by the module that tells it.
	told map[int]proto.Message
	// The pages of the snapshot being received, served one at a time.
	snapshotMu sync.Mutex
	snapshot   []*workerv1.ObjectStatus
	nextPage   uint32
	phase      snapshotPhase
	// Whether the agent started remembering no control plane, until its
	// first snapshot is taken.
	fresh bool
	// The link's last whole snapshot in brief, the version of the rows it
	// was compared with, and the orphans it found: a brief one that finds
	// both the same is answered with those.
	brief   []byte
	rows    string
	orphans []*workerv1.Object
}

// A snapshot holds at most this many resources: a worker of far more than
// the platform places on one is refused.
const maxSnapshot = 1 << 20

func (s *session) hasGreeted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.greeted
}

func (s *session) sessionFeatures() []worker.Feature {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.features
}

func (s *session) hasFeature(f worker.Feature) bool {
	return slices.Contains(s.sessionFeatures(), f)
}

// connect upgrades an agent's request to the link. The token names the worker.
func (w *Workers) connect(rw http.ResponseWriter, r *http.Request) {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	row, err := store.New(w.d.Pool).WorkerByToken(r.Context(), security.Digest(token))
	if db.IsNotFound(err) || token == "" {
		// An agent of a removed worker, or with a rotated token, dials again
		// and again: say so here, where an administrator looks.
		w.log.Warn("an agent with an unknown token was refused", "client", r.RemoteAddr)
		w.refused.WithLabelValues("unknown_token").Inc()
		http.Error(rw, "unknown worker token", http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(rw, "looking the worker up failed", http.StatusInternalServerError)
		return
	}
	ws, err := websocket.Accept(rw, r, &websocket.AcceptOptions{CompressionMode: link.Compression})
	if err != nil {
		return
	}
	s := &session{
		workers: w, worker: row.ID, name: row.Name, digest: security.Digest(token),
		check: make(chan struct{}, 1), tellNow: make(chan struct{}, 1), tellCh: make(chan struct{}, 1), id: uuid.New(),
		told: map[int]proto.Message{},
		log:  logging.For("worker").With("worker", row.Name, "client", r.RemoteAddr),
	}
	s.conn = link.New(w.ctx, ws, s.handle, w.observe, s.log)
	s.conn.RequireHandshake(link.HandshakeTimeout)
	w.mu.Lock()
	w.sessions[s] = struct{}{}
	w.mu.Unlock()
	w.running.Go(s.run)
}

func (s *session) run() {
	agents := s.workers.agents.WithLabelValues(s.name)
	agents.Inc()
	defer func() {
		agents.Dec()
		s.mu.Lock()
		if s.detach != nil {
			s.detach()
			s.forget()
		}
		s.mu.Unlock()
		s.workers.mu.Lock()
		delete(s.workers.sessions, s)
		stillActive := false
		for other := range s.workers.sessions {
			if other.name == s.name {
				stillActive = true
				break
			}
		}
		s.workers.mu.Unlock()
		if !stillActive && s.removed.Load() {
			s.workers.agents.DeleteLabelValues(s.name)
		}
	}()
	go func() {
		// A panic ends this link, not the replica: the agent dials again.
		if err := safe.Do("worker.session", func() error { s.watch(); return nil }); err != nil {
			s.log.Error("watching the link failed", "error", err)
			s.conn.Close(websocket.StatusInternalError, "internal error")
		}
	}()
	err := s.conn.Run()
	s.log.Info("agent disconnected", "reason", err)
}

// watch keeps the worker marked as seen, ends the link once its token was
// rotated or the worker removed, and sends changed settings and revisions.
func (s *session) watch() {
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	revisions := time.NewTicker(revisionsEach)
	defer revisions.Stop()
	s.watchLoop(s.conn.Done(), ticker.C, revisions.C, s.beat, s.tell)
}

func (s *session) watchLoop(done <-chan struct{}, beatC, revC <-chan time.Time, beat, tell func(context.Context) error) {
	quietWindow := s.workers.tellQuietWindow()
	maxWindow := s.workers.tellMaxWindow()
	var (
		quietTimer *time.Timer
		maxTimer   *time.Timer
		quietCh    <-chan time.Time
		maxCh      <-chan time.Time
	)
	stopTellTimers := func() {
		if quietTimer != nil {
			quietTimer.Stop()
			quietTimer, quietCh = nil, nil
		}
		if maxTimer != nil {
			maxTimer.Stop()
			maxTimer, maxCh = nil, nil
		}
	}
	defer stopTellTimers()
	for {
		var err error
		select {
		case <-done:
			return
		case <-beatC:
			err = s.whenGreeted(beat)
		case <-s.check:
			err = s.whenGreeted(beat)
		case <-s.tellNow:
			stopTellTimers()
			err = s.whenGreeted(tell)
		case <-s.tellCh:
			if quietTimer == nil {
				quietTimer = time.NewTimer(quietWindow)
				quietCh = quietTimer.C
				maxTimer = time.NewTimer(maxWindow)
				maxCh = maxTimer.C
			} else {
				quietTimer.Stop()
				quietTimer = time.NewTimer(quietWindow)
				quietCh = quietTimer.C
			}
			continue
		case <-quietCh:
			stopTellTimers()
			err = s.whenGreeted(tell)
		case <-maxCh:
			stopTellTimers()
			err = s.whenGreeted(tell)
		case <-revC:
			stopTellTimers()
			err = s.whenGreeted(tell)
		}
		if err != nil && (s.conn == nil || s.conn.Context().Err() == nil) {
			if s.log != nil {
				s.log.Warn("checking the worker failed", "error", err)
			}
		}
	}
}

func (s *session) whenGreeted(f func(context.Context) error) error {
	if !s.hasGreeted() {
		return nil
	}
	ctx := context.Background()
	if s.conn != nil {
		ctx = s.conn.Context()
	}
	return f(ctx)
}

// tell sends the agent what the modules tell it, when it changed since it
// was last sent. All of it is read every time, which needs no ordering
// between the transactions that change it.
func (s *session) tell(ctx context.Context) error {
	for i, t := range s.workers.tellers {
		if t.feature != nil && !s.hasFeature(*t.feature) {
			continue
		}
		told, err := t.fn(ctx, s.workers.d.Pool, s.worker)
		if err != nil {
			return err
		}
		if told == nil || s.told[i] != nil && proto.Equal(s.told[i], told) {
			continue
		}
		notice, err := frameOf(told)
		if err != nil {
			return err
		}
		if err := s.conn.Notify(notice); err != nil {
			return err
		}
		s.told[i] = told
	}
	return nil
}

func (s *session) beat(ctx context.Context) error {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	current, err := store.New(s.workers.d.Pool).BeatAgent(ctx, store.BeatAgentParams{
		WorkerID: s.worker, Instance: s.instance, Session: s.id,
	})
	if err != nil {
		return err
	}
	if current == 0 {
		s.conn.Close(websocket.StatusPolicyViolation, "a newer link of this agent replaced this one")
		return nil
	}
	row, err := store.New(s.workers.d.Pool).Heartbeat(ctx, s.worker)
	if db.IsNotFound(err) {
		s.removed.Store(true)
		s.conn.Close(websocket.StatusPolicyViolation, "the worker was removed")
		return nil
	}
	if err != nil {
		return err
	}
	previous := bytes.Equal(row.PreviousTokenDigest, s.digest) && row.PreviousTokenUntil != nil && row.PreviousTokenUntil.After(time.Now())
	if !bytes.Equal(row.TokenDigest, s.digest) && !previous {
		s.conn.Close(websocket.StatusPolicyViolation, "the worker's token was rotated")
		return nil
	}
	s.mu.Lock()
	s.workerHeld = row.State == "maintenance"
	mtls, instance := s.mtls, s.instance
	s.mu.Unlock()
	s.hold()
	if err := s.resume(ctx, row); err != nil {
		return err
	}
	configure, err := s.configure(ctx, row, false, mtls, instance)
	if err != nil {
		return err
	}
	s.mu.Lock()
	same := proto.Equal(configure, s.sent)
	s.sent = configure
	s.mu.Unlock()
	if same {
		return nil
	}
	return s.conn.Notify(&workerv1.Frame{Body: &workerv1.Frame_Configure{Configure: configure}})
}

// resume tells the agent that an administrator resumed the worker since the
// link was accepted, once: it leaves maintenance at the epoch and restore
// fence of now. It also recovers an agent that reconnected still holding
// maintenance from before the last resume once the database epoch and restore
// fence match what the administrator resumed.
func (s *session) resume(ctx context.Context, row store.Worker) error {
	s.mu.Lock()
	since, lastResumed, hold := s.since, s.resumed, s.agentHold
	s.mu.Unlock()
	if row.ResumedAt == nil || !row.ResumedAt.After(lastResumed) {
		return nil
	}
	if !row.ResumedAt.After(since) && (WorkerState(row.State) == StateMaintenance || !hold.Active) {
		return nil
	}
	state, err := s.workers.freshState(ctx)
	if err != nil {
		return err
	}
	if !ShouldResume(row, state, hold, since, lastResumed) {
		return nil
	}
	call, cancel := context.WithTimeout(ctx, link.CommandTimeout)
	defer cancel()
	if _, err := s.conn.Call(call, &workerv1.Frame{Body: &workerv1.Frame_Resume{Resume: &workerv1.Resume{
		Epoch:     uint64(state.Epoch),
		RestoreId: state.RestoreID.String(),
	}}}); err != nil {
		return err
	}
	s.mu.Lock()
	s.resumed = *row.ResumedAt
	fenced := s.phase == snapshotFenced
	s.mu.Unlock()
	if fenced {
		// A rejected snapshot never nudged any rows. Start a new link so even
		// older agents and followers send another full comparison immediately.
		s.conn.Close(websocket.StatusNormalClosure, "new snapshot after resume")
	}
	return nil
}

// configure is what the agent is told of its worker and the installation:
// the worker's settings, where the platform is, the installation's epoch,
// whether an administrator put the worker in maintenance, and when supported,
// its mTLS credentials for workspace sidecars.
func (s *session) configure(ctx context.Context, row store.Worker, fresh, mtls bool, instance string) (*workerv1.Configure, error) {
	raw, err := s.workers.settingsOf(row)
	if err != nil {
		return nil, err
	}
	var state store.StateRow
	if fresh {
		state, err = s.workers.freshState(ctx)
	} else {
		state, err = s.workers.state(ctx)
	}
	if err != nil {
		return nil, err
	}
	out := &workerv1.Configure{
		Worker: row.Name, Config: raw, ExternalUrl: platform.ExternalURL(s.workers.d.Settings), WorkerId: row.ID.String(),
		Installation: state.InstallationID.String(), Epoch: uint64(state.Epoch), RestoreId: state.RestoreID.String(),
		Maintenance: row.State == "maintenance", Version: config.Version, Draining: row.State == "draining",
	}
	if mtls {
		sidecarTLS, err := s.ensureAgentTLS(ctx, row, instance)
		if err != nil {
			return nil, err
		}
		out.SidecarTls = sidecarTLS
	}
	return out, nil
}

// ensureAgentTLS returns the session's cached client certificate and CA bundle,
// minting a fresh one on first use, when nearing expiry, or when the cached
// certificate is no longer trusted by the worker's CA bundle. During a CA
// rotation where the previous CA remains in the bundle, only CaCert is updated
// immediately so running sidecars still on the previous CA keep accepting the
// agent while their Secrets converge to the dual-CA bundle.
func (s *session) ensureAgentTLS(ctx context.Context, row store.Worker, instance string) (*workerv1.SidecarAgentTLS, error) {
	wantBundle := caBundle(row.CaCert, row.PrevCaCert)
	now := time.Now()
	s.mu.Lock()
	cached := s.agentTLS
	notExpiring := cached != nil && s.agentTLSExpires.Sub(now) > agentCertRenewBefore
	sameBundle := wantBundle != "" && s.agentTLSCABundle == wantBundle
	s.mu.Unlock()
	if notExpiring && sameBundle {
		return proto.CloneOf(cached), nil
	}
	if notExpiring && wantBundle != "" && certVerifiedByBundle(cached.Cert, wantBundle, now) {
		updated := proto.CloneOf(cached)
		updated.CaCert = wantBundle
		s.mu.Lock()
		s.agentTLS, s.agentTLSCABundle = updated, wantBundle
		s.mu.Unlock()
		return proto.CloneOf(updated), nil
	}
	minted, expires, bundle, err := s.workers.MintAgentTLS(ctx, s.worker, instance)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.agentTLS, s.agentTLSExpires, s.agentTLSCABundle = minted, expires, bundle
	s.mu.Unlock()
	return proto.CloneOf(minted), nil
}

func (w *Workers) settingsOf(row store.Worker) ([]byte, error) {
	cfg, err := w.Effective(row.Overrides)
	if err != nil {
		return nil, err
	}
	cfg.Sidecar.Image = SidecarImage(cfg.Sidecar.Image, row.AgentVersion)
	return json.Marshal(cfg)
}

// SidecarImage is the sidecar a workspace starts with: the one the worker's
// settings name, else the sidecar matching the worker's agent release when
// known, else that of this control plane's release.
func SidecarImage(named, agentVersion string) string {
	if named != "" {
		return named
	}
	tag := agentVersion
	if tag == "" || (tag == "dev" && config.Version != "" && config.Version != "dev") {
		tag = config.Version
	}
	return "ghcr.io/idekube-project/idekube-platform-sidecar:" + tag
}

func (s *session) handle(ctx context.Context, in *workerv1.Frame) (*workerv1.Frame, error) {
	if hello := in.GetHello(); hello != nil {
		return s.hello(ctx, hello)
	}
	if !s.hasGreeted() {
		return nil, errors.New("say hello first")
	}
	switch body := in.Body.(type) {
	case *workerv1.Frame_Inventory:
		raw, err := json.Marshal(inventoryOf(body.Inventory))
		if err != nil {
			return nil, err
		}
		if err := store.New(s.workers.d.Pool).ReportInventory(ctx, store.ReportInventoryParams{ID: s.worker, Inventory: raw}); err != nil {
			return nil, err
		}
		return nil, s.workers.assess(ctx, s.worker)
	case *workerv1.Frame_Changed:
		for kind, ids := range byKind(body.Changed.Objects) {
			if r, ok := s.workers.resource(kind); ok {
				if err := r.Nudge(ctx, s.workers.d.Pool, s.worker, ids); err != nil {
					return nil, err
				}
			}
		}
		return nil, nil
	case *workerv1.Frame_Maintenance:
		return nil, s.maintained(ctx, body.Maintenance)
	case *workerv1.Frame_Health:
		var synced *time.Time
		if body.Health.SyncedAt > 0 {
			at := time.Unix(body.Health.SyncedAt, 0)
			synced = &at
		}
		s.workers.Registry.Leave(s.worker, s.instance, body.Health.Leaving)
		return nil, store.New(s.workers.d.Pool).ReportHealth(ctx, store.ReportHealthParams{
			WorkerID: s.worker, Instance: s.instance, Session: s.id, Unready: body.Health.Unready, SyncedAt: synced,
			Leads: body.Health.Leading, Leaving: body.Health.Leaving,
		})
	case *workerv1.Frame_Logs:
		return nil, s.keep(ctx, body.Logs)
	case *workerv1.Frame_Statuses:
		orphans, err := s.statuses(ctx, body.Statuses)
		if err != nil {
			return nil, err
		}
		return &workerv1.Frame{Body: &workerv1.Frame_Orphans{Orphans: &workerv1.Orphans{Objects: orphans}}}, nil
	case *workerv1.Frame_Digest:
		digested, err := s.digested(ctx, body.Digest)
		return &workerv1.Frame{Body: &workerv1.Frame_Digested{Digested: digested}}, err
	}
	// A frame whose body this release does not know, a newer agent's, has none.
	asked := body(in)
	if asked == nil {
		return nil, link.Unsupported(in)
	}
	serve, ok := s.workers.handlers[asked.ProtoReflect().Descriptor().FullName()]
	if !ok {
		return nil, link.Unsupported(in)
	}
	// A request beyond what this replica serves at once is answered busy, for
	// the agent to ask again; a notice, served one at a time per link, waits.
	lane, laneName := s.workers.askLane(asked)
	if in.Id != 0 {
		select {
		case lane <- struct{}{}:
		default:
			if s.workers.askRejected != nil {
				s.workers.askRejected.WithLabelValues(laneName).Inc()
			}
			return nil, link.ErrBusy
		}
	} else {
		select {
		case lane <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if s.workers.askInFlight != nil {
		s.workers.askInFlight.WithLabelValues(laneName).Inc()
	}
	defer func() {
		if s.workers.askInFlight != nil {
			s.workers.askInFlight.WithLabelValues(laneName).Dec()
		}
		<-lane
	}()
	reply, err := serve(ctx, s.worker, asked)
	if err != nil {
		return nil, err
	}
	return frameOf(reply)
}

// hello records what the agent serves and answers with the worker's settings.
// Only then does the worker's driver attach, so that commands reach an agent
// that knows how to carry them out.
func (s *session) hello(ctx context.Context, hello *workerv1.Hello) (*workerv1.Frame, error) {
	answer, err := s.greet(ctx, hello)
	if err != nil {
		s.log.Warn("an agent was refused", "instance", hello.Instance, "version", hello.Version, "error", err)
		s.workers.refused.WithLabelValues("hello").Inc()
		if hello.Instance != "" {
			// Kept for the administrator to see why the agent is not connected.
			_ = store.New(s.workers.d.Pool).RefuseAgent(ctx, store.RefuseAgentParams{
				WorkerID: s.worker, Instance: hello.Instance, Version: hello.Version,
				Protocol: int32(hello.Protocol), LastError: err.Error(),
			})
		}
	}
	return answer, err
}

// forget marks the link ended, unless a newer one of the instance took over.
func (s *session) forget() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := store.New(s.workers.d.Pool).DetachAgent(ctx, store.DetachAgentParams{
		WorkerID: s.worker, Instance: s.instance, Session: s.id,
	})
	if err != nil {
		s.log.Warn("recording that the agent left failed", "error", err)
	}
}

// replace has every link look now at whether it is still its instance's
// current one, which the database alone says: those this one replaced end,
// on this replica and on the others, and two links accepted at once do
// not end each other.
func (s *session) replace(ctx context.Context) {
	_ = s.workers.recheck(ctx)
	if s.workers.d.Bus != nil {
		if err := s.workers.d.Bus.Publish(ctx, topic); err != nil {
			s.log.Warn("telling the other replicas of a newer link failed", "error", err)
		}
	}
}

func (s *session) greet(ctx context.Context, hello *workerv1.Hello) (*workerv1.Frame, error) {
	if hello.Protocol < link.Oldest || hello.Protocol > link.Protocol {
		return nil, fmt.Errorf("%w: protocol %d; this control plane speaks %d to %d: upgrade the control plane before its agents, "+
			"and the agents to its release or the one before", link.ErrUnsupported, hello.Protocol, link.Oldest, link.Protocol)
	}
	if hello.Instance == "" {
		return nil, link.Invalid(errors.New("the agent did not say which instance it is"))
	}
	features, err := worker.ParseFeatures(hello.Features)
	if err != nil {
		return nil, link.Invalid(err)
	}
	// The release before features were listed: its agents do these.
	if len(features) == 0 && hello.Protocol >= 4 {
		features = worker.Baseline
	}
	scheme := hello.Scheme
	if !slices.Contains([]string{"http", "https"}, scheme) {
		return nil, fmt.Errorf("scheme %q is neither http nor https", scheme)
	}
	domain := strings.TrimSuffix(strings.ToLower(hello.Domain), ".")
	if err := validateWorkerDomain(domain); err != nil {
		return nil, link.Invalid(err)
	}
	q := store.New(s.workers.d.Pool)
	err = q.Greet(ctx, store.GreetParams{ID: s.worker, Domain: domain, Scheme: scheme, AgentVersion: hello.Version})
	if db.IsUniqueViolation(err) {
		return nil, fmt.Errorf("another worker serves workspaces on %s: if this is its cluster, its agent was "+
			"enrolled anew; install the chart with that worker's token instead, rotated on its page", domain)
	}
	if err != nil {
		return nil, err
	}
	row, err := q.GetWorker(ctx, s.worker)
	if err != nil {
		return nil, err
	}
	mtls := slices.Contains(features, worker.SidecarMTLS)
	configure, err := s.configure(ctx, row, true, mtls, hello.Instance)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.greeted {
		return nil, errors.New("hello was already said")
	}
	since, err := q.AttachAgent(ctx, store.AttachAgentParams{
		WorkerID: s.worker, Instance: hello.Instance, Session: s.id, Replica: s.workers.d.Config.Replica,
		Version: hello.Version, Protocol: int32(hello.Protocol), Boot: hello.Boot,
		Features: worker.FeatureNames(features),
	})
	if err != nil {
		return nil, err
	}
	if err := q.PruneAgents(ctx, s.worker); err != nil {
		return nil, err
	}
	s.greeted, s.mtls, s.features, s.sent, s.instance, s.since, s.fresh = true, mtls, slices.Clone(features), configure, hello.Instance, *since, hello.Fresh
	s.conn.HandshakeDone()
	s.workerHeld = row.State == "maintenance"
	s.detach, s.setHeld = s.workers.Registry.AttachHeld(s.worker, hello.Instance, link.Driver{Conn: s.conn}, hello.Kinds, features)
	s.replace(ctx)
	select {
	case s.tellNow <- struct{}{}:
	default:
	}
	s.log.Info("agent connected", "version", hello.Version, "domain", domain)
	return &workerv1.Frame{Body: &workerv1.Frame_Configure{Configure: configure}}, nil
}

var (
	domainLabelRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	agentEpochRe  = regexp.MustCompile(`older than this worker saw, of epoch (\d+)`)
)

// validateWorkerDomain enforces RFC 1035/1123 DNS hostname syntax so an agent
// cannot smuggle URL userinfo, paths, ports, or IP literals into workspace URLs.
func validateWorkerDomain(domain string) error {
	if domain == "" {
		return nil
	}
	if len(domain) > 253 {
		return fmt.Errorf("domain %q exceeds 253 characters", domain)
	}
	if _, err := netip.ParseAddr(domain); err == nil {
		return fmt.Errorf("domain %q must be a DNS name, not an IP address", domain)
	}
	for label := range strings.SplitSeq(domain, ".") {
		if !domainLabelRe.MatchString(label) {
			return fmt.Errorf("domain %q is not a valid DNS domain", domain)
		}
	}
	return nil
}

const (
	// Bounds on agent-reported epochs so a compromised agent cannot inject
	// INT64_MAX to overflow bigint on resume or inflate other workers' epochs.
	maxAgentEpochLead int64 = 10_000_000
	maxAgentEpoch     int64 = 1 << 50
)

func parseAgentEpoch(reason string) (int64, bool) {
	m := agentEpochRe.FindStringSubmatch(reason)
	if len(m) != 2 {
		return 0, false
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	return n, err == nil && n > 0
}

// boundAgentEpoch validates that an agent-reported epoch is strictly positive
// and within both the absolute ceiling and a plausible lead ahead of the
// database's current epoch.
func boundAgentEpoch(reported, currentEpoch int64) (int64, bool) {
	if reported <= 0 || reported > maxAgentEpoch {
		return 0, false
	}
	limit := maxAgentEpoch
	if currentEpoch >= 0 && currentEpoch <= maxAgentEpoch-maxAgentEpochLead {
		limit = currentEpoch + maxAgentEpochLead
	}
	if reported > limit {
		return 0, false
	}
	return reported, true
}

// maintained records whether the agent holds its cluster as it is: while it
// does, the worker's rows are not claimed here.
func (s *session) maintained(ctx context.Context, m *workerv1.Maintenance) error {
	reason := m.GetReason()
	restoreID := m.GetRestoreId()
	if reason != "" {
		s.log.Warn("the agent holds its cluster as it is", "instance", s.instance, "reason", reason)
	}
	var epoch int64
	var hasEpoch bool
	if m.GetEpoch() > 0 && m.GetEpoch() <= uint64(maxAgentEpoch) {
		epoch, hasEpoch = int64(m.GetEpoch()), true
	} else {
		// Legacy fallback for agents that only report their remembered epoch in the reason text.
		epoch, hasEpoch = parseAgentEpoch(reason)
	}
	var boundedEpoch int64
	var maxAllowed int64
	if hasEpoch {
		state, err := s.workers.state(ctx)
		if err != nil {
			return err
		}
		if valid, ok := boundAgentEpoch(epoch, state.Epoch); ok {
			boundedEpoch = valid
			maxAllowed = maxAgentEpoch
			if state.Epoch >= 0 && state.Epoch <= maxAgentEpoch-maxAgentEpochLead {
				maxAllowed = state.Epoch + maxAgentEpochLead
			}
		} else {
			s.log.Warn("ignoring implausible agent-reported epoch",
				"instance", s.instance, "reported", epoch, "current_epoch", state.Epoch)
		}
	}
	s.mu.Lock()
	if reason == "" {
		s.agentHold = MaintenanceHold{}
	} else {
		heldEpoch := boundedEpoch
		if heldEpoch == 0 {
			heldEpoch = s.agentHold.Epoch
		}
		s.agentHold = classifyMaintenanceHold(reason, heldEpoch, restoreID)
	}
	s.mu.Unlock()
	s.hold()
	q := store.New(s.workers.d.Pool)
	if boundedEpoch > 0 {
		if err := q.ObserveWorkerAgentEpoch(ctx, store.ObserveWorkerAgentEpochParams{
			ID:         s.worker,
			Epoch:      boundedEpoch,
			MaxAllowed: maxAllowed,
		}); err != nil {
			return err
		}
	}
	if err := q.ReportMaintenance(ctx, store.ReportMaintenanceParams{
		WorkerID: s.worker, Instance: s.instance, Session: s.id, Maintenance: reason,
	}); err != nil {
		return err
	}
	if reason != "" {
		select {
		case s.check <- struct{}{}:
		default:
		}
	}
	return nil
}

// hold has the worker's rows claimed here only while neither the agent nor
// the database says the worker is in maintenance.
func (s *session) hold() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setHeld(s.phase != snapshotValidated || s.agentHold.Active || s.workerHeld)
}

// behind puts the worker in maintenance: its cluster holds resources of
// generations its rows have not reached, so the database went back, e.g.
// was restored. Acting on those rows could undo what was done since; the
// agents hold the cluster as it is until an administrator resumes it.
func (s *session) behind(ctx context.Context, kind string, ahead []string) error {
	reason := fmt.Sprintf("the cluster holds %d resources of kind %s of a later generation than the database, e.g. %s: "+
		"the database may have been restored", len(ahead), kind, ahead[0])
	s.log.Error("the database is behind the worker's cluster: the worker is put in maintenance", "reason", reason)
	return s.enterMaintenance(ctx, reason)
}

func (s *session) enterMaintenance(ctx context.Context, reason string) (err error) {
	defer func() {
		if err != nil {
			s.conn.Close(websocket.StatusInternalError, "maintenance requires a new snapshot")
		}
	}()
	s.configMu.Lock()
	defer s.configMu.Unlock()
	s.mu.Lock()
	s.phase = snapshotFenced
	s.workerHeld = true
	s.brief, s.orphans = nil, nil
	configure := proto.CloneOf(s.sent)
	s.mu.Unlock()
	s.hold()
	if err := store.New(s.workers.d.Pool).EnterMaintenance(ctx, store.EnterMaintenanceParams{ID: s.worker, Reason: reason}); err != nil {
		return err
	}
	if s.workers.d.Bus != nil {
		if err := s.workers.d.Bus.Publish(ctx, topic); err != nil {
			return err
		}
	}
	if err := s.workers.recheck(ctx); err != nil {
		return err
	}
	configure.Maintenance = true
	configure.Draining = false
	call, cancel := context.WithTimeout(ctx, link.CommandTimeout)
	defer cancel()
	if _, err := s.conn.Call(call, &workerv1.Frame{Body: &workerv1.Frame_Configure{Configure: configure}}); err != nil {
		return err
	}
	s.mu.Lock()
	s.sent = configure
	s.mu.Unlock()
	return nil
}

// wiped puts the worker in maintenance: an agent that remembers no control
// plane lacks resources known to hold data, as in a cluster made anew.
// Taken one at a time, each would be marked lost; an administrator first
// says whether this is the cluster meant. Its rows are looked at again all
// the same, once the worker is resumed.
func (s *session) wiped(ctx context.Context, kind string, lost []string) error {
	reason := fmt.Sprintf("the cluster looks new: it lacks %d resources of kind %s known to hold data, e.g. %s",
		len(lost), kind, lost[0])
	s.log.Error("the worker's cluster lost what it held: the worker is put in maintenance", "reason", reason)
	return s.enterMaintenance(ctx, reason)
}

// keep stores what the agent logged, for administrators to read on the
// worker's page.
func (s *session) keep(ctx context.Context, logs *workerv1.Logs) error {
	lines := logs.Lines
	if logs.Dropped > 0 {
		lines = append([]*workerv1.LogLine{{At: time.Now().UnixMilli(), Level: "WARN",
			Message: fmt.Sprintf("%d lines were left out: the agent logged more than it sends", logs.Dropped)}}, lines...)
	}
	params := store.KeepLogsParams{WorkerID: s.worker, Instance: s.instance}
	for _, line := range lines {
		message := line.Message
		if line.Attributes != "" {
			message += " " + line.Attributes
		}
		params.At = append(params.At, time.UnixMilli(line.At))
		params.Level = append(params.Level, text.Clip(line.Level, 8))
		params.Message = append(params.Message, text.Clip(message, 2000))
	}
	return store.New(s.workers.d.Pool).KeepLogs(ctx, params)
}

// statuses takes a page of a snapshot of what the agent's cluster holds.
// With the last, the whole is compared with the rows of the worker: those
// whose objects are missing, stale or faring otherwise are looked at again,
// so that what the link missed while it was down is caught up with; the
// resources no row stands for are answered, for the agent to remove.
func (s *session) statuses(ctx context.Context, page *workerv1.Statuses) ([]*workerv1.Object, error) {
	s.snapshotMu.Lock()
	defer s.snapshotMu.Unlock()
	s.mu.Lock()
	fresh, fenced := s.fresh, s.phase == snapshotFenced
	s.mu.Unlock()
	if fenced {
		return nil, nil
	}
	if page.Page == 0 {
		s.snapshot = nil
	} else if page.Page != s.nextPage {
		return nil, link.Invalid(errors.New("out-of-order worker snapshot"))
	}
	s.nextPage = page.Page + 1
	s.snapshot = append(s.snapshot, page.Objects...)
	whole, size := s.snapshot, len(s.snapshot)
	if page.Last || size > maxSnapshot {
		s.snapshot = nil
		s.nextPage = 0
	}
	if size > maxSnapshot {
		return nil, link.Invalid(fmt.Errorf("a snapshot of more than %d resources", maxSnapshot))
	}
	if !page.Last {
		return nil, nil
	}
	strangers := page.Strangers
	if strangers == nil {
		strangers = map[string]uint32{}
	}
	counts, err := json.Marshal(strangers)
	if err != nil {
		return nil, err
	}
	if err := store.New(s.workers.d.Pool).ReportStrangers(ctx, store.ReportStrangersParams{ID: s.worker, Counts: counts}); err != nil {
		return nil, err
	}
	seen := map[string]map[string]*workerv1.ObjectStatus{}
	for _, status := range whole {
		if status.GetObject().GetId() == "" {
			return nil, link.Invalid(errors.New("missing snapshot object ID"))
		}
		kind := status.GetObject().GetKind()
		if seen[kind] == nil {
			seen[kind] = map[string]*workerv1.ObjectStatus{}
		}
		seen[kind][status.Object.Id] = status
	}
	features := s.sessionFeatures()
	comparisons := make([]Compared, len(s.workers.resources))
	for i, r := range s.workers.resources {
		compared, err := r.Diff(ctx, s.workers.d.Pool, s.worker, seen[r.Kind], features)
		if err != nil {
			return nil, err
		}
		if len(compared.Ahead) > 0 {
			return nil, s.behind(ctx, r.Kind, compared.Ahead)
		}
		if fresh && len(compared.Lost) > 0 {
			return nil, s.wiped(ctx, r.Kind, compared.Lost)
		}
		comparisons[i] = compared
	}
	var orphans []*workerv1.Object
	for i, r := range s.workers.resources {
		compared := comparisons[i]
		if len(compared.Stale) > 0 {
			s.log.Info("resources the cluster holds otherwise than their rows say are looked at again",
				"kind", r.Kind, "count", len(compared.Stale))
			if err := r.Nudge(ctx, s.workers.d.Pool, s.worker, compared.Stale); err != nil {
				return nil, err
			}
		}
		for _, id := range compared.Orphans {
			orphans = append(orphans, worker.Ref(r.Kind, id))
		}
	}
	// A kind no module owns here is no orphan: it may be a newer release's,
	// and is left alone. The rows are taken as the comparison left them, so
	// that what it nudged is found changed at the next brief snapshot.
	rows, err := s.version(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.brief, s.rows, s.orphans = worker.Digest(whole), rows, orphans
	s.phase, s.fresh = snapshotValidated, false
	s.mu.Unlock()
	s.hold()
	return orphans, nil
}

// version is a hash of every kind's rows of the worker as a snapshot is
// compared with them.
func (s *session) version(ctx context.Context) (string, error) {
	features := s.sessionFeatures()
	parts := make([]string, len(s.workers.resources))
	for i, r := range s.workers.resources {
		v, err := r.Version(ctx, s.workers.d.Pool, s.worker, features)
		if err != nil {
			return "", err
		}
		parts[i] = r.Kind + "=" + v
	}
	return strings.Join(parts, ";"), nil
}

// digested answers a brief snapshot: unchanged when the cluster holds what
// the link's last whole one told and the rows are as they were compared
// with it, so that comparing again would find the same.
func (s *session) digested(ctx context.Context, brief *workerv1.Digest) (*workerv1.Digested, error) {
	rows, err := s.version(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.brief == nil || !bytes.Equal(brief.Hash, s.brief) || rows != s.rows {
		return &workerv1.Digested{}, nil
	}
	return &workerv1.Digested{Unchanged: true, Orphans: s.orphans}, nil
}

// nudgeSessions wakes every session on this replica to re-evaluate its
// worker configuration without flushing cached state or PKI material.
func (w *Workers) nudgeSessions() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for s := range w.sessions {
		select {
		case s.check <- struct{}{}:
		default:
		}
	}
}

// recheck has every session look at its worker now; see topic.
func (w *Workers) recheck(context.Context) error {
	w.invalidateState()
	w.invalidatePKI(uuid.Nil)
	w.nudgeSessions()
	return nil
}

// NudgeRevisions wakes every session on this replica to check for revised
// sidecar configurations now.
func (w *Workers) NudgeRevisions() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for s := range w.sessions {
		select {
		case s.tellCh <- struct{}{}:
		default:
		}
	}
}

// NudgeTell wakes every session across replicas once q commits (or immediately
// if q is not a transaction) so Tell / TellFor hooks run now.
func (w *Workers) NudgeTell(q db.DBTX) {
	if w == nil {
		return
	}
	publish := func(context.Context) { w.NudgeRevisions() }
	if w.d != nil && w.d.Bus != nil {
		publish = w.d.Bus.PublishAfter(RevisionsTopic)
	}
	if tx, ok := q.(*db.Tx); ok {
		tx.OnCommit(publish)
		return
	}
	publish(context.Background())
}

func (w *Workers) nudgeRevisions(context.Context) error {
	w.NudgeRevisions()
	return nil
}

// close ends every link as the server shuts down; the agents reconnect to
// another replica.
func (w *Workers) close(ctx context.Context) {
	w.mu.Lock()
	sessions := make([]*session, 0, len(w.sessions))
	for s := range w.sessions {
		sessions = append(sessions, s)
	}
	w.mu.Unlock()
	for _, s := range sessions {
		s.conn.Close(websocket.StatusGoingAway, "the control plane is shutting down")
	}
	w.stop()
	ended := make(chan struct{})
	go func() {
		w.running.Wait()
		close(ended)
	}()
	select {
	case <-ended:
	case <-ctx.Done():
	}
}
