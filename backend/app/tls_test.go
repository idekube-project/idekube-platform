package app

import (
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/idekube-project/idekube-platform/backend/core/config"
)

func TestAPIListenersRequireValidTLSAndServeBothDuringUpgrade(t *testing.T) {
	dir := t.TempDir()
	tlsServer := httptest.NewTLSServer(http.NotFoundHandler())
	defer tlsServer.Close()
	pair := tlsServer.TLS.Certificates[0]
	cfg := config.Config{Host: "127.0.0.1", TLSCertFile: filepath.Join(dir, "tls.crt"), TLSKeyFile: filepath.Join(dir, "tls.key")}
	if err := os.WriteFile(cfg.TLSCertFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pair.Certificate[0]}), 0o600); err != nil {
		t.Fatal(err)
	}
	if listeners, err := listenAPI(t.Context(), cfg, "127.0.0.1:0"); err == nil || listeners != nil {
		t.Fatal("started a plaintext listener with incomplete TLS configuration")
	}
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.TLSKeyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0o600); err != nil {
		t.Fatal(err)
	}
	listeners, err := listenAPI(t.Context(), cfg, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.TLS != nil) != (r.URL.Path == "/secure") {
			t.Error("unexpected transport")
		}
		w.WriteHeader(http.StatusOK)
	})}
	defer func() { _ = server.Close() }()
	for _, ln := range listeners {
		go func() { _ = server.Serve(ln) }()
	}
	for _, endpoint := range []string{"http://" + listeners[0].Addr().String() + "/legacy", "https://" + listeners[1].Addr().String() + "/secure"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, endpoint, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := tlsServer.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("unexpected status code %d", res.StatusCode)
		}
	}
}
