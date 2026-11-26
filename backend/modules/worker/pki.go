package worker

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/worker/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

const (
	caValidity           = 10 * 365 * 24 * time.Hour
	agentCertTTL         = 7 * 24 * time.Hour
	agentCertRenewBefore = 24 * time.Hour
	sidecarCertTTL       = 30 * 24 * time.Hour
	// Tolerate small clock skew between control plane and worker clusters.
	certBackdate = 5 * time.Minute
)

func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 127)
	n, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, err
	}
	return n.Add(n, big.NewInt(1)), nil
}

// generateCA creates a self-signed ECDSA P-256 CA certificate and PKCS#8 DER
// private key for one worker's agent <-> sidecar mTLS PKI.
func generateCA(workerName string, now time.Time) (certPEM string, keyDER []byte, err error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", nil, fmt.Errorf("generating worker CA key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return "", nil, fmt.Errorf("generating worker CA serial: %w", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return "", nil, fmt.Errorf("marshaling worker CA public key: %w", err)
	}
	ski := sha256.Sum256(pubDER)
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "idekube-worker-" + workerName + "-ca",
			Organization: []string{"idekube"},
		},
		NotBefore:             now.Add(-certBackdate),
		NotAfter:              now.Add(caValidity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
		SubjectKeyId:          ski[:20],
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return "", nil, fmt.Errorf("creating worker CA certificate: %w", err)
	}
	keyDER, err = x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", nil, fmt.Errorf("marshaling worker CA key: %w", err)
	}
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	return certPEM, keyDER, nil
}

// caBundle concatenates the active worker CA and any previous CA retained for
// zero-downtime rotation into one PEM bundle.
func caBundle(current, prev string) string {
	var parts []string
	if trimmed := strings.TrimSpace(current); trimmed != "" {
		parts = append(parts, trimmed)
	}
	if trimmed := strings.TrimSpace(prev); trimmed != "" {
		parts = append(parts, trimmed)
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "\n") + "\n"
}

// certVerifiedByBundle reports whether a PEM-encoded agent client certificate
// chains to a CA inside caBundlePEM at now.
func certVerifiedByBundle(certPEM, caBundlePEM string, now time.Time) bool {
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		return false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return false
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(caBundlePEM)) {
		return false
	}
	_, err = cert.Verify(x509.VerifyOptions{
		Roots:       pool,
		CurrentTime: now,
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	return err == nil
}

func mintLeaf(caCertPEM string, caKeyDER []byte, tmpl *x509.Certificate) (certPEM, keyPEM string, err error) {
	block, _ := pem.Decode([]byte(caCertPEM))
	if block == nil {
		return "", "", errors.New("decoding worker CA certificate PEM")
	}
	caCert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", "", fmt.Errorf("parsing worker CA certificate: %w", err)
	}
	caKey, err := x509.ParsePKCS8PrivateKey(caKeyDER)
	if err != nil {
		return "", "", fmt.Errorf("parsing worker CA private key: %w", err)
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("generating leaf key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return "", "", fmt.Errorf("generating leaf serial: %w", err)
	}
	tmpl.SerialNumber = serial
	tmpl.KeyUsage = x509.KeyUsageDigitalSignature
	tmpl.BasicConstraintsValid = true
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &priv.PublicKey, caKey)
	if err != nil {
		return "", "", fmt.Errorf("signing leaf certificate: %w", err)
	}
	leafKeyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", "", fmt.Errorf("marshaling leaf private key: %w", err)
	}
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: leafKeyDER}))
	return certPEM, keyPEM, nil
}

// mintAgentCert signs a short-lived client certificate for a worker agent.
func mintAgentCert(caCertPEM, prevCACertPEM string, caKeyDER []byte, workerID, instance string, now time.Time) (*workerv1.SidecarAgentTLS, time.Time, error) {
	cn := "idekube-agent:" + workerID
	if instance != "" {
		cn += ":" + instance
	}
	expires := now.Add(agentCertTTL)
	certPEM, keyPEM, err := mintLeaf(caCertPEM, caKeyDER, &x509.Certificate{
		Subject: pkix.Name{
			CommonName:   cn,
			Organization: []string{"idekube"},
		},
		NotBefore:   now.Add(-certBackdate),
		NotAfter:    expires,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	if err != nil {
		return nil, time.Time{}, err
	}
	return &workerv1.SidecarAgentTLS{
		CaCert: caBundle(caCertPEM, prevCACertPEM),
		Cert:   certPEM,
		Key:    keyPEM,
	}, expires, nil
}

// mintSidecarCert signs a server certificate bound to ws-<workspaceID>.idekube.internal.
func mintSidecarCert(caCertPEM, prevCACertPEM string, caKeyDER []byte, workspaceID string, now time.Time) (*workerv1.SidecarTLS, error) {
	if workspaceID == "" {
		return nil, errors.New("workspace id is required to mint sidecar certificate")
	}
	name := worker.SidecarServerName(workspaceID)
	certPEM, keyPEM, err := mintLeaf(caCertPEM, caKeyDER, &x509.Certificate{
		Subject: pkix.Name{
			CommonName:   name,
			Organization: []string{"idekube"},
		},
		DNSNames:    []string{name},
		NotBefore:   now.Add(-certBackdate),
		NotAfter:    now.Add(sidecarCertTTL),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	if err != nil {
		return nil, err
	}
	return &workerv1.SidecarTLS{
		CaCert: caBundle(caCertPEM, prevCACertPEM),
		Cert:   certPEM,
		Key:    keyPEM,
	}, nil
}

// ensureCA returns the worker row with an active CA, lazily bootstrapping one
// under a row lock if the worker does not yet have a CA.
func (w *Workers) ensureCA(ctx context.Context, workerID uuid.UUID) (store.Worker, error) {
	if w.d == nil || w.d.Pool == nil || w.d.Signer == nil {
		return store.Worker{}, errors.New("worker PKI is not initialized")
	}
	row, err := store.New(w.d.Pool).GetWorker(ctx, workerID)
	if err != nil {
		return store.Worker{}, err
	}
	if row.CaCert != "" && len(row.CaKey) > 0 {
		return row, nil
	}
	err = db.In(ctx, w.d.Pool, func(tx *db.Tx) error {
		q := store.New(tx)
		locked, err := q.LockWorker(ctx, workerID)
		if err != nil {
			return err
		}
		if locked.CaCert != "" && len(locked.CaKey) > 0 {
			row = locked
			return nil
		}
		certPEM, keyDER, err := generateCA(locked.Name, time.Now())
		if err != nil {
			return err
		}
		updated, err := q.SetWorkerCA(ctx, store.SetWorkerCAParams{
			ID:         workerID,
			CaCert:     certPEM,
			CaKey:      w.d.Signer.Seal(keyDER),
			PrevCaCert: locked.PrevCaCert,
		})
		if err != nil {
			return err
		}
		row = updated
		return nil
	})
	return row, err
}

// RotateCA replaces a worker's active CA while retaining the previous CA cert
// in prev_ca_cert so existing sidecars and agents stay trusted during rollover,
// and nudges workspaces on the worker to refresh their ws-<id>-tls Secrets.
func (w *Workers) RotateCA(ctx context.Context, workerID uuid.UUID) error {
	if w.d == nil || w.d.Pool == nil || w.d.Signer == nil {
		return errors.New("worker PKI is not initialized")
	}
	err := db.In(ctx, w.d.Pool, func(tx *db.Tx) error {
		q := store.New(tx)
		locked, err := q.LockWorker(ctx, workerID)
		if err != nil {
			return err
		}
		certPEM, keyDER, err := generateCA(locked.Name, time.Now())
		if err != nil {
			return err
		}
		_, err = q.SetWorkerCA(ctx, store.SetWorkerCAParams{
			ID:         workerID,
			CaCert:     certPEM,
			CaKey:      w.d.Signer.Seal(keyDER),
			PrevCaCert: locked.CaCert,
		})
		return err
	})
	if err != nil {
		return err
	}
	if r, ok := w.resource(worker.Workspace); ok && r.Rows != nil && r.Nudge != nil {
		rows, err := r.Rows(ctx, w.d.Pool, workerID)
		if err != nil {
			return err
		}
		ids := make([]string, 0, len(rows))
		for _, row := range rows {
			if !row.Deleting {
				ids = append(ids, row.ID)
			}
		}
		if len(ids) > 0 {
			if err := r.Nudge(ctx, w.d.Pool, workerID, ids); err != nil {
				return err
			}
		}
	}
	if w.d.Bus != nil {
		_ = w.d.Bus.Publish(ctx, topic)
	}
	return nil
}

// MintAgentTLS mints a short-lived client certificate and CA bundle for an
// agent of workerID, lazily bootstrapping the worker's CA if needed.
func (w *Workers) MintAgentTLS(ctx context.Context, workerID uuid.UUID, instance string) (*workerv1.SidecarAgentTLS, time.Time, string, error) {
	row, err := w.ensureCA(ctx, workerID)
	if err != nil {
		return nil, time.Time{}, "", err
	}
	caKeyDER, err := w.d.Signer.Open(row.CaKey)
	if err != nil {
		return nil, time.Time{}, "", fmt.Errorf("opening worker CA key: %w", err)
	}
	tlsCfg, expires, err := mintAgentCert(row.CaCert, row.PrevCaCert, caKeyDER, workerID.String(), instance, time.Now())
	if err != nil {
		return nil, time.Time{}, "", err
	}
	return tlsCfg, expires, tlsCfg.CaCert, nil
}

// MintSidecarTLS mints a per-workspace server certificate and CA bundle for a
// workspace's sidecar on workerID, lazily bootstrapping the worker's CA if needed.
func (w *Workers) MintSidecarTLS(ctx context.Context, workerID uuid.UUID, workspaceID string) (*workerv1.SidecarTLS, error) {
	row, err := w.ensureCA(ctx, workerID)
	if err != nil {
		return nil, err
	}
	caKeyDER, err := w.d.Signer.Open(row.CaKey)
	if err != nil {
		return nil, fmt.Errorf("opening worker CA key: %w", err)
	}
	return mintSidecarCert(row.CaCert, row.PrevCaCert, caKeyDER, workspaceID, time.Now())
}
