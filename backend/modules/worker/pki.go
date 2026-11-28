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
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
	"github.com/idekube-project/idekube-platform/backend/modules/worker/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

const (
	caValidity             = 10 * 365 * 24 * time.Hour
	agentCertTTL           = 7 * 24 * time.Hour
	agentCertRenewBefore   = 24 * time.Hour
	sidecarCertTTL         = 30 * 24 * time.Hour
	sidecarCertRenewBefore = 7 * 24 * time.Hour
	// Tolerate small clock skew between control plane and worker clusters.
	certBackdate = 5 * time.Minute

	caCacheTTL         = 5 * time.Minute
	maxSidecarCerts    = 10000
	caRotateBatchSize  = 25
	caRotateBatchDelay = 5 * time.Second
)

type cachedCA struct {
	cert      *x509.Certificate
	key       any
	caCert    string
	prevCert  string
	bundle    string
	fetchedAt time.Time
}

type sidecarCacheKey struct {
	worker    uuid.UUID
	workspace string
}

type cachedSidecarCert struct {
	tls      *workerv1.SidecarTLS
	expires  time.Time
	caBundle string
}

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

func parseCA(caCertPEM string, caKeyDER []byte) (*x509.Certificate, any, error) {
	block, _ := pem.Decode([]byte(caCertPEM))
	if block == nil {
		return nil, nil, errors.New("decoding worker CA certificate PEM")
	}
	caCert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("parsing worker CA certificate: %w", err)
	}
	caKey, err := x509.ParsePKCS8PrivateKey(caKeyDER)
	if err != nil {
		return nil, nil, fmt.Errorf("parsing worker CA private key: %w", err)
	}
	return caCert, caKey, nil
}

func mintLeafWithCA(caCert *x509.Certificate, caKey any, tmpl *x509.Certificate) (certPEM, keyPEM string, err error) {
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

func mintLeaf(caCertPEM string, caKeyDER []byte, tmpl *x509.Certificate) (certPEM, keyPEM string, err error) {
	caCert, caKey, err := parseCA(caCertPEM, caKeyDER)
	if err != nil {
		return "", "", err
	}
	return mintLeafWithCA(caCert, caKey, tmpl)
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

// mintSidecarCertWithCA signs a server certificate bound to ws-<workspaceID>.idekube.internal.
func mintSidecarCertWithCA(caCert *x509.Certificate, caKey any, bundle, workspaceID string, now time.Time) (*workerv1.SidecarTLS, time.Time, error) {
	if workspaceID == "" {
		return nil, time.Time{}, errors.New("workspace id is required to mint sidecar certificate")
	}
	name := worker.SidecarServerName(workspaceID)
	expires := now.Add(sidecarCertTTL)
	certPEM, keyPEM, err := mintLeafWithCA(caCert, caKey, &x509.Certificate{
		Subject: pkix.Name{
			CommonName:   name,
			Organization: []string{"idekube"},
		},
		DNSNames:    []string{name},
		NotBefore:   now.Add(-certBackdate),
		NotAfter:    expires,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	if err != nil {
		return nil, time.Time{}, err
	}
	return &workerv1.SidecarTLS{
		CaCert: bundle,
		Cert:   certPEM,
		Key:    keyPEM,
	}, expires, nil
}

// mintSidecarCert signs a server certificate bound to ws-<workspaceID>.idekube.internal.
func mintSidecarCert(caCertPEM, prevCACertPEM string, caKeyDER []byte, workspaceID string, now time.Time) (*workerv1.SidecarTLS, error) {
	caCert, caKey, err := parseCA(caCertPEM, caKeyDER)
	if err != nil {
		return nil, err
	}
	tlsCfg, _, err := mintSidecarCertWithCA(caCert, caKey, caBundle(caCertPEM, prevCACertPEM), workspaceID, now)
	return tlsCfg, err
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

// loadCA returns the parsed active CA of workerID from the short-TTL in-memory
// cache, refreshing from PostgreSQL on miss or expiry.
func (w *Workers) loadCA(ctx context.Context, workerID uuid.UUID, now time.Time) (cachedCA, error) {
	w.pkiMu.Lock()
	if c, ok := w.caCache[workerID]; ok && now.Sub(c.fetchedAt) < caCacheTTL {
		w.pkiMu.Unlock()
		return c, nil
	}
	w.pkiMu.Unlock()

	row, err := w.ensureCA(ctx, workerID)
	if err != nil {
		return cachedCA{}, err
	}
	caKeyDER, err := w.d.Signer.Open(row.CaKey)
	if err != nil {
		return cachedCA{}, fmt.Errorf("opening worker CA key: %w", err)
	}
	cert, key, err := parseCA(row.CaCert, caKeyDER)
	if err != nil {
		return cachedCA{}, err
	}
	entry := cachedCA{
		cert:      cert,
		key:       key,
		caCert:    row.CaCert,
		prevCert:  row.PrevCaCert,
		bundle:    caBundle(row.CaCert, row.PrevCaCert),
		fetchedAt: now,
	}
	w.pkiMu.Lock()
	if w.caCache == nil {
		w.caCache = map[uuid.UUID]cachedCA{}
	}
	w.caCache[workerID] = entry
	w.pkiMu.Unlock()
	return entry, nil
}

// invalidatePKI clears cached CA and sidecar certificates for workerID, or for
// all workers when workerID is uuid.Nil.
func (w *Workers) invalidatePKI(workerID uuid.UUID) {
	w.pkiMu.Lock()
	defer w.pkiMu.Unlock()
	if workerID == uuid.Nil {
		clear(w.caCache)
		clear(w.sidecarCache)
		return
	}
	delete(w.caCache, workerID)
	for k := range w.sidecarCache {
		if k.worker == workerID {
			delete(w.sidecarCache, k)
		}
	}
}

// ForgetSidecarTLS evicts a workspace's cached sidecar TLS certificate, e.g.
// when the workspace stops or is deleted.
func (w *Workers) ForgetSidecarTLS(workerID uuid.UUID, workspaceID string) {
	w.pkiMu.Lock()
	delete(w.sidecarCache, sidecarCacheKey{worker: workerID, workspace: workspaceID})
	w.pkiMu.Unlock()
}

// staggerWorkspaceNudges schedules non-deleting workspaces on workerID in
// bounded batches spaced by caRotateBatchDelay so CA rotation rolls out
// smoothly instead of thundering-herding every pod at once.
func (w *Workers) staggerWorkspaceNudges(ctx context.Context, q db.DBTX, workerID uuid.UUID, now time.Time) (int, error) {
	r, ok := w.resource(worker.Workspace)
	if !ok || r.Rows == nil || (r.NudgeAt == nil && r.Nudge == nil) {
		return 0, nil
	}
	rows, err := r.Rows(ctx, q, workerID)
	if err != nil {
		return 0, err
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if !row.Deleting {
			ids = append(ids, row.ID)
		}
	}
	batchIdx := 0
	for chunk := range slices.Chunk(ids, caRotateBatchSize) {
		at := now.Add(time.Duration(batchIdx) * caRotateBatchDelay)
		batchIdx++
		if r.NudgeAt != nil {
			if err := r.NudgeAt(ctx, q, workerID, chunk, at); err != nil {
				return 0, err
			}
		} else if err := r.Nudge(ctx, q, workerID, chunk); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

// rotateCATx rotates workerID's CA inside tx, stages staggered workspace
// rollover nudges, and schedules post-commit PKI cache invalidation and bus
// notification.
func (w *Workers) rotateCATx(ctx context.Context, tx *db.Tx, workerID uuid.UUID) (name string, nudged int, err error) {
	if w.d == nil || w.d.Signer == nil {
		return "", 0, errors.New("worker PKI is not initialized")
	}
	q := store.New(tx)
	locked, err := q.LockWorker(ctx, workerID)
	if db.IsNotFound(err) {
		return "", 0, apierr.NotFound("not_found", "worker not found")
	}
	if err != nil {
		return "", 0, err
	}
	now := time.Now()
	certPEM, keyDER, err := generateCA(locked.Name, now)
	if err != nil {
		return "", 0, err
	}
	if _, err := q.SetWorkerCA(ctx, store.SetWorkerCAParams{
		ID:         workerID,
		CaCert:     certPEM,
		CaKey:      w.d.Signer.Seal(keyDER),
		PrevCaCert: locked.CaCert,
	}); err != nil {
		return "", 0, err
	}
	nudged, err = w.staggerWorkspaceNudges(ctx, tx, workerID, now)
	if err != nil {
		return "", 0, err
	}
	tx.OnCommit(func(context.Context) { w.invalidatePKI(workerID) })
	if w.d.Bus != nil {
		tx.OnCommit(w.d.Bus.PublishAfter(topic))
	}
	return locked.Name, nudged, nil
}

// RotateCA replaces a worker's active CA while retaining the previous CA cert
// in prev_ca_cert so existing sidecars and agents stay trusted during rollover,
// and nudges workspaces on the worker in staggered batches to refresh their
// ws-<id>-tls Secrets.
func (w *Workers) RotateCA(ctx context.Context, workerID uuid.UUID) error {
	if w.d == nil || w.d.Pool == nil || w.d.Signer == nil {
		return errors.New("worker PKI is not initialized")
	}
	return db.In(ctx, w.d.Pool, func(tx *db.Tx) error {
		_, _, err := w.rotateCATx(ctx, tx, workerID)
		return err
	})
}

// MintAgentTLS mints a short-lived client certificate and CA bundle for an
// agent of workerID, lazily bootstrapping the worker's CA if needed.
func (w *Workers) MintAgentTLS(ctx context.Context, workerID uuid.UUID, instance string) (*workerv1.SidecarAgentTLS, time.Time, string, error) {
	now := time.Now()
	ca, err := w.loadCA(ctx, workerID, now)
	if err != nil {
		return nil, time.Time{}, "", err
	}
	cn := "idekube-agent:" + workerID.String()
	if instance != "" {
		cn += ":" + instance
	}
	expires := now.Add(agentCertTTL)
	certPEM, keyPEM, err := mintLeafWithCA(ca.cert, ca.key, &x509.Certificate{
		Subject: pkix.Name{
			CommonName:   cn,
			Organization: []string{"idekube"},
		},
		NotBefore:   now.Add(-certBackdate),
		NotAfter:    expires,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	if err != nil {
		return nil, time.Time{}, "", err
	}
	return &workerv1.SidecarAgentTLS{
		CaCert: ca.bundle,
		Cert:   certPEM,
		Key:    keyPEM,
	}, expires, ca.bundle, nil
}

// MintSidecarTLS returns a per-workspace server certificate and CA bundle for
// a workspace's sidecar on workerID, reusing a cached certificate while it
// matches the active CA bundle and is not nearing expiry.
func (w *Workers) MintSidecarTLS(ctx context.Context, workerID uuid.UUID, workspaceID string) (*workerv1.SidecarTLS, error) {
	now := time.Now()
	ca, err := w.loadCA(ctx, workerID, now)
	if err != nil {
		return nil, err
	}
	return w.mintSidecarTLSWithCA(ca, workerID, workspaceID, now)
}

func (w *Workers) mintSidecarTLSWithCA(ca cachedCA, workerID uuid.UUID, workspaceID string, now time.Time) (*workerv1.SidecarTLS, error) {
	key := sidecarCacheKey{worker: workerID, workspace: workspaceID}
	w.pkiMu.Lock()
	if entry, ok := w.sidecarCache[key]; ok && entry.caBundle == ca.bundle && entry.expires.Sub(now) > sidecarCertRenewBefore {
		cloned := proto.CloneOf(entry.tls)
		w.pkiMu.Unlock()
		return cloned, nil
	}
	w.pkiMu.Unlock()

	minted, expires, err := mintSidecarCertWithCA(ca.cert, ca.key, ca.bundle, workspaceID, now)
	if err != nil {
		return nil, err
	}
	w.pkiMu.Lock()
	if w.sidecarCache == nil {
		w.sidecarCache = map[sidecarCacheKey]cachedSidecarCert{}
	}
	if len(w.sidecarCache) >= maxSidecarCerts {
		for k, v := range w.sidecarCache {
			if v.expires.Sub(now) <= sidecarCertRenewBefore {
				delete(w.sidecarCache, k)
			}
		}
		if len(w.sidecarCache) >= maxSidecarCerts {
			for k := range w.sidecarCache {
				delete(w.sidecarCache, k)
				break
			}
		}
	}
	w.sidecarCache[key] = cachedSidecarCert{tls: proto.CloneOf(minted), expires: expires, caBundle: ca.bundle}
	w.pkiMu.Unlock()
	return minted, nil
}

const resealCASAttempts = 5

type workerCAKeyStore interface {
	ListWorkerCAKeys(ctx context.Context) ([]store.ListWorkerCAKeysRow, error)
	GetWorkerCAKey(ctx context.Context, id uuid.UUID) ([]byte, error)
	UpdateWorkerCAKey(ctx context.Context, arg store.UpdateWorkerCAKeyParams) (int64, error)
}

func (w *Workers) reseal(ctx context.Context, tx *db.Tx) (int, error) {
	return resealWorkerCAKeys(ctx, store.New(tx), w.d.Signer)
}

// resealWorkerCAKeys re-encrypts stale worker CA private keys using ciphertext
// compare-and-swap so concurrent CA rotations or deletions are never clobbered.
func resealWorkerCAKeys(ctx context.Context, q workerCAKeyStore, signer *security.Signer) (int, error) {
	rows, err := q.ListWorkerCAKeys(ctx)
	if err != nil {
		return 0, err
	}
	updated := 0
	for _, row := range rows {
		cur := row.CaKey
		applied := false
		for range resealCASAttempts {
			sealed, changed, err := signer.Reseal(cur)
			if err != nil {
				return updated, err
			}
			if !changed {
				applied = true
				break
			}
			n, err := q.UpdateWorkerCAKey(ctx, store.UpdateWorkerCAKeyParams{
				ID:       row.ID,
				CaKey:    sealed,
				OldCaKey: cur,
			})
			if err != nil {
				return updated, err
			}
			if n > 0 {
				updated++
				applied = true
				break
			}
			latest, err := q.GetWorkerCAKey(ctx, row.ID)
			if db.IsNotFound(err) {
				applied = true
				break
			}
			if err != nil {
				return updated, err
			}
			cur = latest
		}
		if !applied {
			return updated, fmt.Errorf("resealing worker %s CA key: exceeded %d CAS retries", row.ID, resealCASAttempts)
		}
	}
	return updated, nil
}
