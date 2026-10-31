package apiserver_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	apitestv1 "github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1"
	"github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1/apitestv1connect"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/iam"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
	"github.com/idekube-project/idekube-platform/internal/gen/idekube"
)

const (
	tokenAlice        = "alice"
	tokenBob          = "bob"
	tokenSuspended    = "suspended"
	tokenReadPAT      = "read-pat"
	tokenAgent        = "agent-shard-a"
	tokenRegistration = "registration-shard-a"
	shardA            = "shard-a"
	teamA             = "01j9b0000000000000000000t1"
	teamB             = "01j9b0000000000000000000t2"
)

// users is the fake user credential table; agents the fake service credential table, which also accepts an Agent
// registration token so that the principal kind check has something to reject.
func users() map[string]iam.Principal {
	return map[string]iam.Principal{
		tokenAlice:     {Type: iam.PrincipalUser, ID: "01j9a0000000000000000alice", SessionID: "s1", Unrestricted: true, Status: iam.UserStatusActive},
		tokenBob:       {Type: iam.PrincipalUser, ID: "01j9a00000000000000000bob0", SessionID: "s2", Unrestricted: true, Status: iam.UserStatusActive},
		tokenSuspended: {Type: iam.PrincipalUser, ID: "01j9a00000000000000susp00", Unrestricted: true, Status: iam.UserStatusSuspended},
		tokenReadPAT:   {Type: iam.PrincipalUser, ID: "01j9a0000000000000000alice", Scopes: []string{"example.read"}, Status: iam.UserStatusActive},
	}
}

func agents() map[string]iam.Principal {
	return map[string]iam.Principal{
		tokenAgent:        {Type: iam.PrincipalService, Kind: idekube.Principal_AGENT, ID: "01j9s000000000000000agent0", SubjectRef: shardA},
		tokenRegistration: {Type: iam.PrincipalService, Kind: idekube.Principal_AGENT_REGISTRATION, ID: "01j9s00000000000000000reg0", SubjectRef: shardA},
	}
}

// storedExamples is the fake example table: the team of each stored example.
func storedExamples() map[string]string {
	return map[string]string{"ex-1": teamA, "ex-2": teamB}
}

func lookupExample(_ context.Context, id string) (apiserver.Resource, error) {
	teamID, ok := storedExamples()[id]
	if !ok {
		return apiserver.Resource{}, fmt.Errorf("example %s: %w", id, db.ErrNotFound)
	}
	return apiserver.Resource{TeamID: teamID}, nil
}

type tokenResolver struct {
	principals map[string]iam.Principal
	mu         sync.Mutex
	hosts      []string
}

func (r *tokenResolver) Resolve(_ context.Context, req *http.Request) (iam.Principal, error) {
	r.mu.Lock()
	r.hosts = append(r.hosts, req.Host)
	r.mu.Unlock()
	token, ok := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
	if principal, known := r.principals[token]; ok && known {
		return principal, nil
	}
	return iam.Principal{Type: iam.PrincipalAnonymous}, nil
}

func (r *tokenResolver) lastHost() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.hosts) == 0 {
		return ""
	}
	return r.hosts[len(r.hosts)-1]
}

type authorizeCall struct {
	principal  iam.Principal
	permission string
	resource   apiserver.Resource
}

// fakeAuthorizer allows the permissions in allowed, and only to principals in allowedUsers and on resources of
// allowedTeams when those are set; err makes every decision fail.
type fakeAuthorizer struct {
	allowed      map[string]bool
	allowedUsers map[string]bool
	allowedTeams map[string]bool
	err          error
	mu           sync.Mutex
	calls        []authorizeCall
}

func (a *fakeAuthorizer) Authorize(_ context.Context, principal iam.Principal, permission string, resource apiserver.Resource) (apiserver.Decision, error) {
	a.mu.Lock()
	a.calls = append(a.calls, authorizeCall{principal: principal, permission: permission, resource: resource})
	a.mu.Unlock()
	if a.err != nil {
		return apiserver.Decision{}, a.err
	}
	via := &apiserver.Via{Kind: "base", Role: "owner", TeamID: resource.TeamID}
	if !a.allowed[permission] || (a.allowedUsers != nil && !a.allowedUsers[principal.ID]) || (a.allowedTeams != nil && !a.allowedTeams[resource.TeamID]) {
		return apiserver.Decision{Allowed: false, Via: via}, nil
	}
	return apiserver.Decision{Allowed: true, Via: via}, nil
}

func (a *fakeAuthorizer) callCount() int {
	return len(a.recorded())
}

func (a *fakeAuthorizer) recorded() []authorizeCall {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]authorizeCall(nil), a.calls...)
}

// memDB is an in-memory TxRunner: a transaction stages its writes and applies them only on commit. commitErr, when
// set, is returned by every commit after its writes were applied, as when the connection fails before the server's answer.
type memDB struct {
	mu        sync.Mutex
	audit     []observability.AuditEvent
	writes    []string
	keys      map[memKeyID]memKey
	commits   int
	rollbacks int
	commitErr error
}

// memKeyID scopes an Idempotency-Key to its principal, as the primary key of idempotency_keys does.
type memKeyID struct {
	principal, key string
}

type memKey struct {
	method         string
	hash, response []byte
	completed      bool
}

func newMemDB() *memDB {
	return &memDB{keys: map[memKeyID]memKey{}}
}

type memTx struct {
	db     *memDB
	staged []func()
	keys   map[memKeyID]memKey
}

func (t *memTx) Exec(context.Context, string, ...any) (int64, error) {
	return 0, errors.New("memTx runs no SQL")
}

func (t *memTx) Query(context.Context, string, ...any) (db.Rows, error) {
	return nil, errors.New("memTx runs no SQL")
}

func (t *memTx) QueryRow(context.Context, string, ...any) db.Row {
	return errRow{}
}

type errRow struct{}

func (errRow) Scan(...any) error { return errors.New("memTx runs no SQL") }

func (d *memDB) InTx(ctx context.Context, _ db.TxOptions, fn func(ctx context.Context, tx db.Tx) error) error {
	tx := &memTx{db: d, keys: map[memKeyID]memKey{}}
	if err := fn(ctx, tx); err != nil {
		d.mu.Lock()
		d.rollbacks++
		d.mu.Unlock()
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, apply := range tx.staged {
		apply()
	}
	for key, rec := range tx.keys {
		d.keys[key] = rec
	}
	d.commits++
	return d.commitErr
}

func stage(tx db.Tx, apply func(d *memDB)) error {
	mtx, ok := tx.(*memTx)
	if !ok {
		return fmt.Errorf("transaction %T is not a memTx", tx)
	}
	mtx.staged = append(mtx.staged, func() { apply(mtx.db) })
	return nil
}

func (d *memDB) snapshot() (audit []observability.AuditEvent, writes []string, commits int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]observability.AuditEvent(nil), d.audit...), append([]string(nil), d.writes...), d.commits
}

// memIdempotency implements db.IdempotencyStore on memDB with the same reuse rules as the real store.
type memIdempotency struct{}

func (memIdempotency) Begin(_ context.Context, tx db.Tx, key, principalID, method string, requestHash []byte) (db.IdempotencyRecord, bool, error) {
	mtx := tx.(*memTx)
	id := memKeyID{principal: principalID, key: key}
	mtx.db.mu.Lock()
	rec, existing := mtx.db.keys[id]
	mtx.db.mu.Unlock()
	if !existing {
		mtx.keys[id] = memKey{method: method, hash: requestHash}
		return db.IdempotencyRecord{Key: key}, false, nil
	}
	if rec.method != method || !bytes.Equal(rec.hash, requestHash) {
		return db.IdempotencyRecord{}, false, fmt.Errorf("key reused: %w", db.ErrConflict)
	}
	return db.IdempotencyRecord{Key: key, Response: rec.response, Completed: rec.completed}, true, nil
}

func (memIdempotency) Complete(_ context.Context, tx db.Tx, key, principalID string, response []byte) error {
	mtx := tx.(*memTx)
	id := memKeyID{principal: principalID, key: key}
	rec, ok := mtx.keys[id]
	if !ok || rec.completed {
		return fmt.Errorf("complete %q: %w", key, db.ErrConflict)
	}
	if response == nil {
		response = []byte{}
	}
	rec.response, rec.completed = response, true
	mtx.keys[id] = rec
	return nil
}

// memAuditor records events on memDB; failOutcome makes every Record of that outcome fail.
type memAuditor struct {
	failOutcome atomic.Value
}

func (a *memAuditor) Record(_ context.Context, tx db.Tx, ev observability.AuditEvent) error {
	if err := ev.Validate(); err != nil {
		return err
	}
	if fail, _ := a.failOutcome.Load().(observability.Outcome); fail == ev.Outcome {
		return errors.New("injected audit failure")
	}
	return stage(tx, func(d *memDB) { d.audit = append(d.audit, ev) })
}

// exampleHandler writes display names through the joining runner, so its writes belong to the RPC transaction.
type exampleHandler struct {
	runner     db.TxRunner
	executions atomic.Int64
	logLine    string
	getErr     error
	mu         sync.Mutex
	hosts      []string
}

func (h *exampleHandler) GetExample(ctx context.Context, req *apitestv1.GetExampleRequest) (*apitestv1.GetExampleResponse, error) {
	h.mu.Lock()
	h.hosts = append(h.hosts, apiserver.RequestHost(ctx))
	h.mu.Unlock()
	if h.logLine != "" {
		observability.Logger(ctx).Info(h.logLine)
	}
	if h.getErr != nil {
		return nil, h.getErr
	}
	return &apitestv1.GetExampleResponse{Example: &apitestv1.Example{Id: req.GetExampleId()}}, nil
}

func (h *exampleHandler) UpdateExample(ctx context.Context, req *apitestv1.UpdateExampleRequest) (*apitestv1.UpdateExampleResponse, error) {
	h.executions.Add(1)
	if h.logLine != "" {
		observability.Logger(ctx).Info(h.logLine, "displayName", req.GetDisplayName())
	}
	err := h.runner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return writeExample(ctx, tx, req.GetExampleId(), req.GetDisplayName())
	})
	if err != nil {
		return nil, err
	}
	if req.GetDisplayName() == displayNameFailAfterWrite {
		return nil, apiserver.NewError(connect.CodeFailedPrecondition, "EXAMPLE_NOT_READY", "example not ready", nil)
	}
	return &apitestv1.UpdateExampleResponse{Example: &apitestv1.Example{Id: req.GetExampleId(), DisplayName: req.GetDisplayName()}}, nil
}

func (h *exampleHandler) CreateExampleToken(ctx context.Context, req *apitestv1.CreateExampleTokenRequest) (*apitestv1.CreateExampleTokenResponse, error) {
	h.executions.Add(1)
	value := fmt.Sprintf("secret-%s-%d", req.GetName(), h.executions.Load())
	return &apitestv1.CreateExampleTokenResponse{Token: &apitestv1.ExampleToken{Id: req.GetName(), Value: value}}, nil
}

type agentHandler struct {
	runner db.TxRunner
}

func (h *agentHandler) ReportExample(ctx context.Context, req *apitestv1.ReportExampleRequest) (*apitestv1.ReportExampleResponse, error) {
	if err := apiserver.RequireSubject(ctx, req.GetShardId()); err != nil {
		return nil, err
	}
	err := h.runner.InTx(ctx, db.TxOptions{}, func(ctx context.Context, tx db.Tx) error {
		return writeExample(ctx, tx, req.GetExampleId(), "reported")
	})
	if err != nil {
		return nil, err
	}
	return &apitestv1.ReportExampleResponse{ExampleId: req.GetExampleId()}, nil
}

const displayNameFailAfterWrite = "fail-after-write"

// writeExample is the business write of the example handlers: staged on memDB, or a row in PostgreSQL.
func writeExample(ctx context.Context, tx db.Tx, exampleID, displayName string) error {
	if _, ok := tx.(*memTx); ok {
		return stage(tx, func(d *memDB) { d.writes = append(d.writes, exampleID+"="+displayName) })
	}
	_, err := tx.Exec(ctx, `INSERT INTO apiserver_test_examples (example_id, display_name) VALUES ($1, $2)
		ON CONFLICT (example_id) DO UPDATE SET display_name = EXCLUDED.display_name`, exampleID, displayName)
	return err
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// env is one API server with fakes; tests adjust fields before start.
type env struct {
	t          *testing.T
	config     apiserver.Config
	deps       apiserver.Dependencies
	runner     db.TxRunner
	mem        *memDB
	auditor    *memAuditor
	users      *tokenResolver
	agents     *tokenResolver
	authorizer *fakeAuthorizer
	examples   *exampleHandler
	// exampleImpl serves ExampleService when set; examples otherwise. agentImpl likewise replaces agentHandler.
	exampleImpl apitestv1connect.ExampleServiceHandler
	agentImpl   apitestv1connect.ExampleAgentServiceHandler
	// extra services are registered after the example services.
	extra     []apiserver.Service
	resources map[protoreflect.Name]apiserver.ResourceResolver
	logs      *syncBuffer
	spans     *tracetest.SpanRecorder
	registry  *prometheus.Registry
	server    *apiserver.Server
	http      *httptest.Server
}

func newEnv(t *testing.T) *env {
	t.Helper()
	mem := newMemDB()
	e := &env{
		t:          t,
		config:     apiserver.Config{TrustedProxyHeader: apiserver.TrustedProxyHeaderXForwarded},
		mem:        mem,
		auditor:    &memAuditor{},
		users:      &tokenResolver{principals: users()},
		agents:     &tokenResolver{principals: agents()},
		authorizer: &fakeAuthorizer{allowed: map[string]bool{"example.read": true, "example.update": true}},
		resources:  map[protoreflect.Name]apiserver.ResourceResolver{"UpdateExample": apiserver.StoredResource("example", "example_id", lookupExample)},
		logs:       &syncBuffer{},
		spans:      tracetest.NewSpanRecorder(),
		registry:   prometheus.NewRegistry(),
	}
	e.useRunner(mem, memIdempotency{})
	return e
}

func (e *env) useRunner(runner db.TxRunner, store db.IdempotencyStore) {
	e.t.Helper()
	joining, err := apiserver.NewJoiningTxRunner(runner)
	if err != nil {
		e.t.Fatal(err)
	}
	e.runner = runner
	e.examples = &exampleHandler{runner: joining}
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(e.spans))
	e.deps = apiserver.Dependencies{
		Users:             e.users,
		ServicePrincipals: map[idekube.Principal]iam.PrincipalResolver{idekube.Principal_AGENT: e.agents},
		Authorizer:        e.authorizer,
		Auditor:           e.auditor,
		AuditAction: func(method protoreflect.MethodDescriptor) string {
			return "example." + strings.ToLower(string(method.Name()))
		},
		TxRunner:    runner,
		Idempotency: store,
		Registerer:  e.registry,
		Tracer:      provider.Tracer("apiserver-test"),
		Propagator:  propagation.TraceContext{},
		Logger:      observability.NewLogger(e.logs, slog.LevelDebug, "apiserver-test"),
	}
}

func (e *env) services() []apiserver.Service {
	joining, err := apiserver.NewJoiningTxRunner(e.runner)
	if err != nil {
		e.t.Fatal(err)
	}
	var agent apitestv1connect.ExampleAgentServiceHandler = &agentHandler{runner: joining}
	if e.agentImpl != nil {
		agent = e.agentImpl
	}
	var examples apitestv1connect.ExampleServiceHandler = e.examples
	if e.exampleImpl != nil {
		examples = e.exampleImpl
	}
	return append([]apiserver.Service{
		{
			Descriptor: apitestv1.File_idekube_apitest_v1_example_proto.Services().ByName("ExampleService"),
			Register:   func(s *connect.Server) { apitestv1connect.RegisterExampleServiceHandler(s, examples) },
			Resources:  e.resources,
		},
		{
			Descriptor: apitestv1.File_idekube_apitest_v1_example_proto.Services().ByName("ExampleAgentService"),
			Register:   func(s *connect.Server) { apitestv1connect.RegisterExampleAgentServiceHandler(s, agent) },
		},
	}, e.extra...)
}

func (e *env) start() *env {
	e.t.Helper()
	server, err := apiserver.New(e.config, e.deps, e.services()...)
	if err != nil {
		e.t.Fatalf("apiserver.New: %v", err)
	}
	e.server = server
	mux := http.NewServeMux()
	mux.Handle("/api/", server.Handler())
	e.http = httptest.NewUnstartedServer(mux)
	e.http.EnableHTTP2 = true
	e.http.StartTLS()
	e.t.Cleanup(e.http.Close)
	return e
}

func (e *env) exampleClient(options ...connecthttp.Option) apitestv1connect.ExampleServiceClient {
	return apitestv1connect.NewExampleServiceClient(connect.NewClient(connecthttp.NewTransport(e.http.Client(), e.http.URL+"/api", options...)))
}

func (e *env) agentClient() apitestv1connect.ExampleAgentServiceClient {
	return apitestv1connect.NewExampleAgentServiceClient(connect.NewClient(connecthttp.NewTransport(e.http.Client(), e.http.URL+"/api")))
}

// callContext returns a client context that sends token as a bearer credential plus the extra headers (name, value...).
func callContext(ctx context.Context, token string, headers ...string) context.Context {
	ctx, info := connect.NewClientContext(ctx)
	if token != "" {
		info.RequestHeader().Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		info.RequestHeader().Set(headers[i], headers[i+1])
	}
	return ctx
}

// doREST calls a REST alias with token as the bearer credential and returns the status and body.
func doREST(t *testing.T, e *env, method, path, token, body string, headers ...string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, e.http.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := e.http.Client().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(raw)
}

func requireCode(t *testing.T, err error, code connect.Code, reason string) {
	t.Helper()
	if got := connect.CodeOf(err); got != code {
		t.Fatalf("code = %v, want %v (err %v)", got, code, err)
	}
	if got := apiserver.ErrorReason(err); got != reason {
		t.Fatalf("reason = %q, want %q (err %v)", got, reason, err)
	}
}

func eventsWith(events []observability.AuditEvent, outcome observability.Outcome) []observability.AuditEvent {
	var matched []observability.AuditEvent
	for _, ev := range events {
		if ev.Outcome == outcome {
			matched = append(matched, ev)
		}
	}
	return matched
}
