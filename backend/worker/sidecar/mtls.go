package sidecar

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
)

const (
	caCertFile  = "ca.crt"
	tlsCertFile = "tls.crt"
	tlsKeyFile  = "tls.key"
)

// tlsLoader loads and hot-reloads the sidecar's server certificate, key and
// worker CA bundle from disk so Kubernetes Secret updates take effect on the
// next TLS handshake without restarting the workspace pod.
type tlsLoader struct {
	dir string
	log *slog.Logger

	mu      sync.RWMutex
	caRaw   []byte
	certRaw []byte
	keyRaw  []byte
	cert    *tls.Certificate
	caPool  *x509.CertPool
}

func newTLSLoader(dir string, log *slog.Logger) (*tlsLoader, error) {
	if log == nil {
		log = slog.Default()
	}
	l := &tlsLoader{dir: dir, log: log}
	if err := l.reload(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *tlsLoader) reload() error {
	caRaw, err := os.ReadFile(filepath.Join(l.dir, caCertFile))
	if err != nil {
		return fmt.Errorf("reading sidecar CA bundle: %w", err)
	}
	certRaw, err := os.ReadFile(filepath.Join(l.dir, tlsCertFile))
	if err != nil {
		return fmt.Errorf("reading sidecar server certificate: %w", err)
	}
	keyRaw, err := os.ReadFile(filepath.Join(l.dir, tlsKeyFile))
	if err != nil {
		return fmt.Errorf("reading sidecar server key: %w", err)
	}

	l.mu.RLock()
	unchanged := l.cert != nil && l.caPool != nil &&
		bytes.Equal(caRaw, l.caRaw) && bytes.Equal(certRaw, l.certRaw) && bytes.Equal(keyRaw, l.keyRaw)
	l.mu.RUnlock()
	if unchanged {
		return nil
	}

	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caRaw) {
		return errors.New("parsing sidecar CA bundle: no valid certificates found")
	}
	cert, err := tls.X509KeyPair(certRaw, keyRaw)
	if err != nil {
		return fmt.Errorf("parsing sidecar server key pair: %w", err)
	}

	l.mu.Lock()
	l.caRaw, l.certRaw, l.keyRaw = caRaw, certRaw, keyRaw
	l.cert, l.caPool = &cert, pool
	l.mu.Unlock()
	return nil
}

func (l *tlsLoader) current() (*tls.Certificate, *x509.CertPool) {
	if err := l.reload(); err != nil {
		// Keep serving the last valid key pair if files are mid-update.
		l.log.Warn("reloading sidecar TLS material failed; keeping previous certificates", "error", err)
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.cert, l.caPool
}

func (l *tlsLoader) serverTLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		ClientAuth: tls.RequireAndVerifyClientCert,
		GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
			cert, pool := l.current()
			return &tls.Config{
				MinVersion:   tls.VersionTLS12,
				ClientAuth:   tls.RequireAndVerifyClientCert,
				ClientCAs:    pool,
				Certificates: []tls.Certificate{*cert},
			}, nil
		},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			cert, _ := l.current()
			return cert, nil
		},
	}
}
