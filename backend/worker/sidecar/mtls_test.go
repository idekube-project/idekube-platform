package sidecar

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

type testCA struct {
	cert    *x509.Certificate
	key     *ecdsa.PrivateKey
	certPEM []byte
}

func newTestCA(t *testing.T, cn string) *testCA {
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
	return &testCA{
		cert:    cert,
		key:     key,
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
	}
}

func (ca *testCA) issue(t *testing.T, serial int64, cn string, dnsNames []string, eku x509.ExtKeyUsage) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(serial),
		Subject:               pkix.Name{CommonName: cn},
		DNSNames:              dnsNames,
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
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
}

func writeTLSFiles(t *testing.T, dir string, caPEM, certPEM, keyPEM []byte) {
	t.Helper()
	for name, data := range map[string][]byte{
		caCertFile:  caPEM,
		tlsCertFile: certPEM,
		tlsKeyFile:  keyPEM,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSidecarMTLSAgentListenerAndHotReload(t *testing.T) {
	ca1 := newTestCA(t, "worker-ca-1")
	wsID := "ws123"
	serverName := worker.SidecarServerName(wsID)
	srvCert1, srvKey1 := ca1.issue(t, 10, serverName, []string{serverName}, x509.ExtKeyUsageServerAuth)
	cliCert1, cliKey1 := ca1.issue(t, 11, "idekube-agent", nil, x509.ExtKeyUsageClientAuth)

	untrustedCA := newTestCA(t, "attacker-ca")
	badCliCert, badCliKey := untrustedCA.issue(t, 20, "attacker", nil, x509.ExtKeyUsageClientAuth)

	dir, tasks, tlsDir := t.TempDir(), t.TempDir(), t.TempDir()
	writeTLSFiles(t, tlsDir, ca1.certPEM, srvCert1, srvKey1)

	s := New(Options{
		Dir:         dir,
		TasksDir:    tasks,
		Workspace:   wsID,
		Token:       "access-tok",
		AgentToken:  "agent-tok",
		Listen:      "127.0.0.1:0",
		AgentListen: "127.0.0.1:0",
		TLSDir:      tlsDir,
		Log:         slog.New(slog.DiscardHandler),
	})

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("sidecar Run returned error: %v", err)
		}
	})

	for deadline := time.Now().Add(5 * time.Second); s.HTTPAddr() == "" || s.AgentAddr() == ""; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for sidecar listeners")
		}
	}

	doGet := func(client *http.Client, url string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		return client.Do(req)
	}

	// Plain HTTP listener must NOT serve /agent/v1/* when mTLS is active,
	// while still serving /healthz.
	resp, err := doGet(http.DefaultClient, "http://"+s.HTTPAddr()+"/agent/v1/revision")
	if err != nil {
		t.Fatalf("plain HTTP GET /agent/v1/revision failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("plain HTTP /agent/v1/revision status = %d, want 404", resp.StatusCode)
	}

	reqPut, _ := http.NewRequestWithContext(t.Context(), http.MethodPut, "http://"+s.HTTPAddr()+"/agent/v1/config", strings.NewReader(`{"revision":"1"}`))
	reqPut.Header.Set("Authorization", "Bearer agent-tok")
	resp, err = http.DefaultClient.Do(reqPut)
	if err != nil {
		t.Fatalf("plain HTTP PUT /agent/v1/config failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("plain HTTP /agent/v1/config status = %d, want 404", resp.StatusCode)
	}

	makeClient := func(rootPEM []byte, name string, certPEM, keyPEM []byte) *http.Client {
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(rootPEM)
		cfg := &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool, ServerName: name}
		if len(certPEM) > 0 {
			pair, err := tls.X509KeyPair(certPEM, keyPEM)
			if err != nil {
				t.Fatal(err)
			}
			cfg.Certificates = []tls.Certificate{pair}
		}
		return &http.Client{Transport: &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true}}
	}

	// Missing client cert is rejected by the TLS handshake.
	noCertClient := makeClient(ca1.certPEM, serverName, nil, nil)
	if resp, err := doGet(noCertClient, "https://"+s.AgentAddr()+"/agent/v1/revision"); err == nil {
		_ = resp.Body.Close()
		t.Fatal("handshake succeeded without client certificate")
	}

	// Client cert signed by an untrusted CA is rejected.
	badCAClient := makeClient(ca1.certPEM, serverName, badCliCert, badCliKey)
	if resp, err := doGet(badCAClient, "https://"+s.AgentAddr()+"/agent/v1/revision"); err == nil {
		_ = resp.Body.Close()
		t.Fatal("handshake succeeded with client certificate from untrusted CA")
	}

	// Wrong ServerName is rejected by client verification of server SAN.
	wrongSNIClient := makeClient(ca1.certPEM, worker.SidecarServerName("other"), cliCert1, cliKey1)
	if resp, err := doGet(wrongSNIClient, "https://"+s.AgentAddr()+"/agent/v1/revision"); err == nil {
		_ = resp.Body.Close()
		t.Fatal("handshake succeeded with mismatched ServerName")
	}

	// Valid mTLS client cert without valid Bearer token is still rejected (403).
	goodClient := makeClient(ca1.certPEM, serverName, cliCert1, cliKey1)
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+s.AgentAddr()+"/agent/v1/revision", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	resp, err = goodClient.Do(req)
	if err != nil {
		t.Fatalf("valid mTLS request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong bearer token over mTLS got status %d, want 403", resp.StatusCode)
	}

	// Valid mTLS client cert + valid Bearer token pushes config successfully.
	req, _ = http.NewRequestWithContext(t.Context(), http.MethodPut, "https://"+s.AgentAddr()+"/agent/v1/config", strings.NewReader(`{"revision":"3","env":{"K":"V"}}`))
	req.Header.Set("Authorization", "Bearer agent-tok")
	resp, err = goodClient.Do(req)
	if err != nil {
		t.Fatalf("valid mTLS PUT /config failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"revision":3}` {
		t.Fatalf("PUT /config = %d %s, want 200 {\"revision\":3}", resp.StatusCode, body)
	}

	// Healthz passes on plain HTTP once configured.
	resp, err = doGet(http.DefaultClient, "http://"+s.HTTPAddr()+"/healthz")
	if err != nil {
		t.Fatalf("GET /healthz failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /healthz = %d, want 200", resp.StatusCode)
	}

	// Rotate CA and server certificate on disk without restarting the sidecar:
	// new client certs from ca2 must immediately be accepted and old ca1 certs rejected.
	ca2 := newTestCA(t, "worker-ca-2")
	srvCert2, srvKey2 := ca2.issue(t, 30, serverName, []string{serverName}, x509.ExtKeyUsageServerAuth)
	cliCert2, cliKey2 := ca2.issue(t, 31, "idekube-agent", nil, x509.ExtKeyUsageClientAuth)
	writeTLSFiles(t, tlsDir, ca2.certPEM, srvCert2, srvKey2)

	// Previous CA client cert must now be rejected.
	if resp, err := doGet(goodClient, "https://"+s.AgentAddr()+"/agent/v1/revision"); err == nil {
		_ = resp.Body.Close()
		t.Fatal("old CA client cert still accepted after CA rotation")
	}

	// Rotated CA client cert must succeed on the same running sidecar.
	rotatedClient := makeClient(ca2.certPEM, serverName, cliCert2, cliKey2)
	req, _ = http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+s.AgentAddr()+"/agent/v1/revision", nil)
	req.Header.Set("Authorization", "Bearer agent-tok")
	resp, err = rotatedClient.Do(req)
	if err != nil {
		t.Fatalf("rotated mTLS GET /revision failed: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"revision":3}` {
		t.Fatalf("rotated GET /revision = %d %s, want 200 {\"revision\":3}", resp.StatusCode, body)
	}
}

func TestSidecarFailsClosedWhenTLSDirMissingFiles(t *testing.T) {
	s := New(Options{
		Dir:         t.TempDir(),
		TasksDir:    t.TempDir(),
		Listen:      "127.0.0.1:0",
		AgentListen: "127.0.0.1:0",
		TLSDir:      t.TempDir(), // empty directory
		Log:         slog.New(slog.DiscardHandler),
	})
	if err := s.Run(t.Context()); err == nil {
		t.Fatal("expected sidecar.Run to fail closed when TLSDir has no certs")
	}
}
