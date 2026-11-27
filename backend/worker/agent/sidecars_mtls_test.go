package agent

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/worker"
	"github.com/idekube-project/idekube-platform/backend/worker/sidecar"
)

type agentTestCA struct {
	cert    *x509.Certificate
	key     *ecdsa.PrivateKey
	certPEM string
}

func newAgentTestCA(t *testing.T, cn string) *agentTestCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &agentTestCA{
		cert:    cert,
		key:     key,
		certPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
	}
}

func (ca *agentTestCA) sign(t *testing.T, serial int64, cn string, dns []string, eku x509.ExtKeyUsage) (certPEM, keyPEM string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(serial),
		Subject:               pkix.Name{CommonName: cn},
		DNSNames:              dns,
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{eku},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
}

type noopCluster struct{ remembering }

func (n *noopCluster) Configure(worker.Config) {}
func (n *noopCluster) Identify(string)         {}

func TestAgentSidecarCallUsesMTLSAndFallsBackOnlyForLegacy(t *testing.T) {
	ca := newAgentTestCA(t, "worker-ca")
	wsID := "ws-mtls-1"
	srvCert, srvKey := ca.sign(t, 2, worker.SidecarServerName(wsID), []string{worker.SidecarServerName(wsID)}, x509.ExtKeyUsageServerAuth)
	cliCert, cliKey := ca.sign(t, 3, "idekube-agent", nil, x509.ExtKeyUsageClientAuth)

	tlsDir := t.TempDir()
	for name, val := range map[string]string{"ca.crt": ca.certPEM, "tls.crt": srvCert, "tls.key": srvKey} {
		if err := os.WriteFile(filepath.Join(tlsDir, name), []byte(val), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	sc := sidecar.New(sidecar.Options{
		Dir:         t.TempDir(),
		TasksDir:    t.TempDir(),
		Workspace:   wsID,
		Token:       "access-tok",
		AgentToken:  "sidecar-tok",
		Listen:      "127.0.0.1:0",
		AgentListen: "127.0.0.1:0",
		TLSDir:      tlsDir,
		Log:         slog.New(slog.DiscardHandler),
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- sc.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("sidecar Run error: %v", err)
		}
	})
	for deadline := time.Now().Add(5 * time.Second); sc.AgentAddr() == ""; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for sidecar mTLS listener")
		}
	}

	a := New(Options{Cluster: &noopCluster{}, Log: slog.New(slog.DiscardHandler)})
	target := worker.SidecarTarget{
		Workspace:    wsID,
		Address:      sc.HTTPAddr(),
		AgentAddress: sc.AgentAddr(),
		MTLS:         true,
		Token:        "sidecar-tok",
	}

	// Without Configure.SidecarTls, mTLS target fails closed (never downgrades to HTTP).
	if _, err := a.sidecarCall(t.Context(), target, http.MethodGet, "/revision", nil); err == nil {
		t.Fatal("mTLS call succeeded before agent received TLS credentials")
	}

	// Deliver worker CA + agent client cert via Configure.
	if err := a.apply(t.Context(), &workerv1.Configure{
		Installation: "i1",
		WorkerId:     "w1",
		Epoch:        1,
		Config:       []byte(`{}`),
		SidecarTls: &workerv1.SidecarAgentTLS{
			CaCert: ca.certPEM,
			Cert:   cliCert,
			Key:    cliKey,
		},
	}); err != nil {
		t.Fatalf("agent apply Configure failed: %v", err)
	}

	// mTLS PUT /config and GET /revision succeed against :7071 with ServerName verification.
	rev, err := a.sidecarCall(t.Context(), target, http.MethodPut, "/config", []byte(`{"revision":"5","env":{"X":"1"}}`))
	if err != nil || rev != 5 {
		t.Fatalf("mTLS PUT /config = (%d, %v), want (5, nil)", rev, err)
	}
	rev, err = a.sidecarCall(t.Context(), target, http.MethodGet, "/revision", nil)
	if err != nil || rev != 5 {
		t.Fatalf("mTLS GET /revision = (%d, %v), want (5, nil)", rev, err)
	}

	// Calling the same sidecar under a DIFFERENT workspace ID must fail ServerName verification.
	impersonated := target
	impersonated.Workspace = "other-workspace"
	if _, err := a.sidecarCall(t.Context(), impersonated, http.MethodGet, "/revision", nil); err == nil {
		t.Fatal("agent accepted sidecar certificate whose SAN did not match target workspace")
	}

	// Rotating worker CA and client/server certs via Configure + Secret disk update works seamlessly.
	ca2 := newAgentTestCA(t, "worker-ca-2")
	srvCert2, srvKey2 := ca2.sign(t, 12, worker.SidecarServerName(wsID), []string{worker.SidecarServerName(wsID)}, x509.ExtKeyUsageServerAuth)
	cliCert2, cliKey2 := ca2.sign(t, 13, "idekube-agent", nil, x509.ExtKeyUsageClientAuth)
	for name, val := range map[string]string{"ca.crt": ca2.certPEM, "tls.crt": srvCert2, "tls.key": srvKey2} {
		if err := os.WriteFile(filepath.Join(tlsDir, name), []byte(val), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.apply(t.Context(), &workerv1.Configure{
		Installation: "i1",
		WorkerId:     "w1",
		Epoch:        2,
		Config:       []byte(`{}`),
		SidecarTls: &workerv1.SidecarAgentTLS{
			CaCert: ca2.certPEM,
			Cert:   cliCert2,
			Key:    cliKey2,
		},
	}); err != nil {
		t.Fatalf("agent apply rotated Configure failed: %v", err)
	}
	rev, err = a.sidecarCall(t.Context(), target, http.MethodGet, "/revision", nil)
	if err != nil || rev != 5 {
		t.Fatalf("rotated mTLS GET /revision = (%d, %v), want (5, nil)", rev, err)
	}

	// Legacy pre-upgrade pod (!MTLS) still falls back to plain HTTP Address.
	legacySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer legacy-tok" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"revision":9}`))
	}))
	t.Cleanup(legacySrv.Close)
	legacyAddr := strings.TrimPrefix(legacySrv.URL, "http://")
	rev, err = a.sidecarCall(t.Context(), worker.SidecarTarget{
		Workspace: "legacy-ws",
		Address:   legacyAddr,
		MTLS:      false,
		Token:     "legacy-tok",
	}, http.MethodGet, "/revision", nil)
	if err != nil || rev != 9 {
		t.Fatalf("legacy HTTP GET /revision = (%d, %v), want (9, nil)", rev, err)
	}
}

type staleTLSCluster struct {
	noopCluster
	wantCA string
	stale  []string
}

func (c *staleTLSCluster) StaleSidecarTLS(wantCABundle string, _ time.Time, _ time.Duration) ([]string, error) {
	c.wantCA = wantCABundle
	return c.stale, nil
}

func TestAgentSyncSidecarTLSReportsStaleWorkspaces(t *testing.T) {
	ca := newAgentTestCA(t, "worker-ca")
	cliCert, cliKey := ca.sign(t, 4, "idekube-agent", nil, x509.ExtKeyUsageClientAuth)
	cluster := &staleTLSCluster{stale: []string{"ws-expiring", "ws-old-ca"}}
	a := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
	if err := a.apply(t.Context(), &workerv1.Configure{
		Installation: "i1", WorkerId: "w1", Epoch: 1, Config: []byte(`{}`),
		SidecarTls: &workerv1.SidecarAgentTLS{CaCert: ca.certPEM, Cert: cliCert, Key: cliKey},
	}); err != nil {
		t.Fatal(err)
	}
	a.syncSidecarTLS(time.Now())
	if cluster.wantCA != ca.certPEM {
		t.Fatalf("StaleSidecarTLS received wrong CA bundle")
	}
	changed := a.drain()
	if len(changed) != 2 {
		t.Fatalf("expected 2 changed workspaces queued for TLS renewal, got %v", changed)
	}
}

type poolCluster struct {
	noopCluster
	mu      sync.Mutex
	targets []worker.SidecarTarget
}

func (c *poolCluster) Sidecars() ([]worker.SidecarTarget, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]worker.SidecarTarget, len(c.targets))
	copy(out, c.targets)
	return out, nil
}

func TestSidecarWorkerPoolIsNotBlockedByOneHangingPod(t *testing.T) {
	hanging := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(hanging.Close)

	configured := make(chan string, 32)
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		configured <- r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"revision":1}`))
	}))
	t.Cleanup(fast.Close)

	targets := []worker.SidecarTarget{
		{Workspace: "ws-hang", Container: "c-hang", Address: strings.TrimPrefix(hanging.URL, "http://"), Token: "hang-tok"},
	}
	const fastCount = 8
	for i := range fastCount {
		targets = append(targets, worker.SidecarTarget{
			Workspace: "ws-fast-" + string(rune('a'+i)),
			Container: "c-fast-" + string(rune('a'+i)),
			Address:   strings.TrimPrefix(fast.URL, "http://"),
			Token:     "tok-" + string(rune('a'+i)),
		})
	}

	cluster := &poolCluster{targets: targets}
	a := New(Options{Cluster: cluster, Log: slog.New(slog.DiscardHandler)})
	a.leading.Store(true)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.pushToSidecars(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	a.residecar <- struct{}{}
	deadline := time.After(2 * time.Second)
	seen := 0
	for seen < fastCount {
		select {
		case <-configured:
			seen++
		case <-deadline:
			t.Fatalf("only %d/%d fast sidecars pushed while 1 pod hung (worker pool blocked!)", seen, fastCount)
		}
	}

	// Enqueue 4 newly arriving sidecars while ws-hang is STILL blocked:
	// without a wg.Wait() batch barrier, all 4 must be pushed immediately.
	cluster.mu.Lock()
	for i := range 4 {
		cluster.targets = append(cluster.targets, worker.SidecarTarget{
			Workspace: "ws-wave2-" + string(rune('a'+i)),
			Container: "c-wave2-" + string(rune('a'+i)),
			Address:   strings.TrimPrefix(fast.URL, "http://"),
			Token:     "tok-w2-" + string(rune('a'+i)),
		})
	}
	cluster.mu.Unlock()
	a.residecar <- struct{}{}

	deadline2 := time.After(2 * time.Second)
	wave2 := 0
	for wave2 < 4 {
		select {
		case <-configured:
			wave2++
		case <-deadline2:
			t.Fatalf("only %d/4 wave-2 sidecars pushed while hanging pod still active", wave2)
		}
	}
}
