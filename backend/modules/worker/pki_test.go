package worker

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/modules/worker/store"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

func parseCertPEM(t *testing.T, raw string) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode([]byte(raw))
	if block == nil {
		t.Fatal("failed to decode PEM certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("failed to parse X.509 certificate: %v", err)
	}
	return cert
}

func TestWorkerPKIGenerationAndMinting(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	caCertPEM, caKeyDER, err := generateCA("gpu-lab", now)
	if err != nil {
		t.Fatalf("generateCA failed: %v", err)
	}
	caCert := parseCertPEM(t, caCertPEM)
	if !caCert.IsCA || !caCert.BasicConstraintsValid || !caCert.MaxPathLenZero {
		t.Fatalf("CA constraints unexpected: IsCA=%v Basic=%v MaxPathLenZero=%v",
			caCert.IsCA, caCert.BasicConstraintsValid, caCert.MaxPathLenZero)
	}
	if caCert.KeyUsage&x509.KeyUsageCertSign == 0 {
		t.Fatalf("CA missing KeyUsageCertSign: %v", caCert.KeyUsage)
	}

	// Sealed CA key round-trips cleanly through core/security Signer.
	signer := security.NewSigner("test-secret-key")
	sealed := signer.Seal(caKeyDER)
	opened, err := signer.Open(sealed)
	if err != nil {
		t.Fatalf("opening sealed CA key failed: %v", err)
	}

	// Agent client certificate has ClientAuth EKU and validates against worker CA.
	agentTLS, expires, err := mintAgentCert(caCertPEM, "", opened, "worker-1", "pod-a", now)
	if err != nil {
		t.Fatalf("mintAgentCert failed: %v", err)
	}
	if !expires.Equal(now.Add(agentCertTTL)) {
		t.Fatalf("agent cert expiry = %v, want %v", expires, now.Add(agentCertTTL))
	}
	clientCert := parseCertPEM(t, agentTLS.Cert)
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(agentTLS.CaCert)) {
		t.Fatal("failed to parse CA bundle")
	}
	if _, err := clientCert.Verify(x509.VerifyOptions{
		Roots:       roots,
		CurrentTime: now,
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}); err != nil {
		t.Fatalf("agent client cert failed ClientAuth verification: %v", err)
	}
	if _, err := clientCert.Verify(x509.VerifyOptions{
		Roots:       roots,
		CurrentTime: now,
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err == nil {
		t.Fatal("agent client cert unexpectedly passed ServerAuth verification")
	}

	// Per-workspace sidecar server certificate has ServerAuth EKU and DNS SAN ws-<id>.idekube.internal.
	sidecarTLS, err := mintSidecarCert(caCertPEM, "", opened, "abc123", now)
	if err != nil {
		t.Fatalf("mintSidecarCert failed: %v", err)
	}
	serverCert := parseCertPEM(t, sidecarTLS.Cert)
	if _, err := serverCert.Verify(x509.VerifyOptions{
		Roots:       roots,
		DNSName:     worker.SidecarServerName("abc123"),
		CurrentTime: now,
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err != nil {
		t.Fatalf("sidecar server cert failed verification: %v", err)
	}
	if _, err := serverCert.Verify(x509.VerifyOptions{
		Roots:       roots,
		DNSName:     worker.SidecarServerName("other"),
		CurrentTime: now,
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err == nil {
		t.Fatal("sidecar server cert unexpectedly matched another workspace's DNS name")
	}

	// CA bundle carrying previous CA trusts both old and newly rotated leaves.
	newCACertPEM, newCAKeyDER, err := generateCA("gpu-lab", now.Add(time.Hour))
	if err != nil {
		t.Fatalf("second generateCA failed: %v", err)
	}
	rotatedAgent, _, err := mintAgentCert(newCACertPEM, caCertPEM, newCAKeyDER, "worker-1", "pod-a", now.Add(time.Hour))
	if err != nil {
		t.Fatalf("mintAgentCert with prev CA failed: %v", err)
	}
	dualRoots := x509.NewCertPool()
	if !dualRoots.AppendCertsFromPEM([]byte(rotatedAgent.CaCert)) {
		t.Fatal("failed to parse dual CA bundle")
	}
	if _, err := serverCert.Verify(x509.VerifyOptions{
		Roots:       dualRoots,
		DNSName:     worker.SidecarServerName("abc123"),
		CurrentTime: now.Add(time.Hour),
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err != nil {
		t.Fatalf("existing sidecar cert was not trusted by rotated dual-CA bundle: %v", err)
	}
	rotatedClientCert := parseCertPEM(t, rotatedAgent.Cert)
	if _, err := rotatedClientCert.Verify(x509.VerifyOptions{
		Roots:       dualRoots,
		CurrentTime: now.Add(time.Hour),
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}); err != nil {
		t.Fatalf("new agent client cert was not trusted by rotated dual-CA bundle: %v", err)
	}
}

func TestSessionEnsureAgentTLSZeroDowntimeCARotation(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	ca1Cert, ca1Key, err := generateCA("w1", now)
	if err != nil {
		t.Fatal(err)
	}
	ca2Cert, _, err := generateCA("w1", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	ca3Cert, _, err := generateCA("w1", now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	initial, expires, err := mintAgentCert(ca1Cert, "", ca1Key, "w1", "agent-0", now)
	if err != nil {
		t.Fatal(err)
	}
	s := &session{
		agentTLS:         initial,
		agentTLSExpires:  expires,
		agentTLSCABundle: initial.CaCert,
	}

	// First rotation (ca1 -> prev_ca_cert, ca2 -> ca_cert): cached ca1-signed client
	// cert stays valid under ca2+ca1, so ensureAgentTLS updates only CaCert without
	// breaking running sidecars that still only hold ca1.
	got, err := s.ensureAgentTLS(t.Context(), store.Worker{CaCert: ca2Cert, PrevCaCert: ca1Cert}, "agent-0")
	if err != nil {
		t.Fatalf("ensureAgentTLS during rotation failed: %v", err)
	}
	if got.Cert != initial.Cert || got.Key != initial.Key {
		t.Fatal("ensureAgentTLS replaced still-trusted client cert during dual-CA rotation")
	}
	if want := caBundle(ca2Cert, ca1Cert); got.CaCert != want {
		t.Fatal("ensureAgentTLS did not update CaCert to dual-CA bundle")
	}

	// Once ca1 leaves the bundle (second rotation ca2 -> prev, ca3 -> current),
	// certVerifiedByBundle returns false so a fresh client cert must be minted.
	if certVerifiedByBundle(got.Cert, caBundle(ca3Cert, ca2Cert), now.Add(2*time.Minute)) {
		t.Fatal("ca1-signed cert unexpectedly verified against ca3+ca2 bundle")
	}
}

func TestSidecarTLSCacheReusesAndInvalidates(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	ca1Cert, ca1KeyDER, err := generateCA("w1", now)
	if err != nil {
		t.Fatal(err)
	}
	parsedCert1, parsedKey1, err := parseCA(ca1Cert, ca1KeyDER)
	if err != nil {
		t.Fatal(err)
	}
	ca1 := cachedCA{cert: parsedCert1, key: parsedKey1, caCert: ca1Cert, bundle: caBundle(ca1Cert, ""), fetchedAt: now}

	w := &Workers{}
	workerID := uuid.New()

	first, err := w.mintSidecarTLSWithCA(ca1, workerID, "ws-1", now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := w.mintSidecarTLSWithCA(ca1, workerID, "ws-1", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if first.Cert != second.Cert || first.Key != second.Key {
		t.Fatal("expected cached sidecar TLS cert to be reused on subsequent reconcile ticks")
	}

	// Approaching renewal window triggers a fresh mint.
	renewed, err := w.mintSidecarTLSWithCA(ca1, workerID, "ws-1", now.Add(sidecarCertTTL-sidecarCertRenewBefore+time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if renewed.Cert == first.Cert {
		t.Fatal("expected fresh sidecar cert within renewal window")
	}

	// CA rotation (new bundle) triggers a fresh mint immediately.
	ca2Cert, ca2KeyDER, err := generateCA("w1", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	parsedCert2, parsedKey2, err := parseCA(ca2Cert, ca2KeyDER)
	if err != nil {
		t.Fatal(err)
	}
	ca2 := cachedCA{cert: parsedCert2, key: parsedKey2, caCert: ca2Cert, prevCert: ca1Cert, bundle: caBundle(ca2Cert, ca1Cert), fetchedAt: now.Add(time.Hour)}
	rotated, err := w.mintSidecarTLSWithCA(ca2, workerID, "ws-1", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if rotated.Cert == renewed.Cert || rotated.CaCert != ca2.bundle {
		t.Fatal("expected new sidecar cert with dual-CA bundle after CA rotation")
	}

	// ForgetSidecarTLS evicts entry.
	w.ForgetSidecarTLS(workerID, "ws-1")
	afterForget, err := w.mintSidecarTLSWithCA(ca2, workerID, "ws-1", now.Add(time.Hour+time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if afterForget.Cert == rotated.Cert {
		t.Fatal("expected fresh mint after ForgetSidecarTLS")
	}
}

type fakeCAKeyStore struct {
	initial []store.ListWorkerCAKeysRow
	current map[uuid.UUID][]byte
	onCAS   func(id uuid.UUID, attempt int)
	calls   map[uuid.UUID]int
}

func (f *fakeCAKeyStore) ListWorkerCAKeys(context.Context) ([]store.ListWorkerCAKeysRow, error) {
	return f.initial, nil
}

func (f *fakeCAKeyStore) GetWorkerCAKey(_ context.Context, id uuid.UUID) ([]byte, error) {
	v, ok := f.current[id]
	if !ok {
		return nil, pgx.ErrNoRows
	}
	return v, nil
}

func (f *fakeCAKeyStore) UpdateWorkerCAKey(_ context.Context, arg store.UpdateWorkerCAKeyParams) (int64, error) {
	if f.calls == nil {
		f.calls = map[uuid.UUID]int{}
	}
	f.calls[arg.ID]++
	if f.onCAS != nil {
		f.onCAS(arg.ID, f.calls[arg.ID])
	}
	cur, ok := f.current[arg.ID]
	if !ok || !bytes.Equal(cur, arg.OldCaKey) {
		return 0, nil
	}
	f.current[arg.ID] = append([]byte(nil), arg.CaKey...)
	return 1, nil
}

func TestResealWorkerCAKeysUsesCiphertextCAS(t *testing.T) {
	oldSigner := security.NewSigner("old-secret-key")
	newSigner := security.NewSigner("new-secret-key", "old-secret-key")

	t.Run("concurrent CA rotation under new key is never clobbered", func(t *testing.T) {
		id := uuid.New()
		staleKey := oldSigner.Seal([]byte("ca-key-v1"))
		rotatedKey := newSigner.Seal([]byte("ca-key-v2-rotated"))
		st := &fakeCAKeyStore{
			initial: []store.ListWorkerCAKeysRow{{ID: id, CaKey: staleKey}},
			current: map[uuid.UUID][]byte{id: staleKey},
		}
		st.onCAS = func(wid uuid.UUID, attempt int) {
			if attempt == 1 {
				st.current[wid] = rotatedKey
			}
		}

		updated, err := resealWorkerCAKeys(t.Context(), st, newSigner)
		if err != nil {
			t.Fatalf("resealWorkerCAKeys failed: %v", err)
		}
		if updated != 0 {
			t.Fatalf("updated = %d, want 0 (rotated key already uses current key)", updated)
		}
		plain, err := newSigner.Open(st.current[id])
		if err != nil || string(plain) != "ca-key-v2-rotated" {
			t.Fatalf("CA key was clobbered: got %q, err=%v", plain, err)
		}
	})

	t.Run("concurrent stale update retries CAS and succeeds", func(t *testing.T) {
		id := uuid.New()
		staleV1 := oldSigner.Seal([]byte("ca-key-v1"))
		staleV2 := oldSigner.Seal([]byte("ca-key-v2-old-replica"))
		st := &fakeCAKeyStore{
			initial: []store.ListWorkerCAKeysRow{{ID: id, CaKey: staleV1}},
			current: map[uuid.UUID][]byte{id: staleV1},
		}
		st.onCAS = func(wid uuid.UUID, attempt int) {
			if attempt == 1 {
				st.current[wid] = staleV2
			}
		}

		updated, err := resealWorkerCAKeys(t.Context(), st, newSigner)
		if err != nil {
			t.Fatalf("resealWorkerCAKeys failed: %v", err)
		}
		if updated != 1 || st.calls[id] != 2 {
			t.Fatalf("updated=%d calls=%d, want 1 and 2", updated, st.calls[id])
		}
		if newSigner.Stale(st.current[id]) {
			t.Fatal("reloaded CA key is still stale after CAS retry")
		}
		plain, err := newSigner.Open(st.current[id])
		if err != nil || string(plain) != "ca-key-v2-old-replica" {
			t.Fatalf("got %q, want ca-key-v2-old-replica", plain)
		}
	})

	t.Run("concurrent clear or worker deletion never resurrects old key", func(t *testing.T) {
		clearedID := uuid.New()
		deletedID := uuid.New()
		staleA := oldSigner.Seal([]byte("ca-key-a"))
		staleB := oldSigner.Seal([]byte("ca-key-b"))
		st := &fakeCAKeyStore{
			initial: []store.ListWorkerCAKeysRow{
				{ID: clearedID, CaKey: staleA},
				{ID: deletedID, CaKey: staleB},
			},
			current: map[uuid.UUID][]byte{
				clearedID: staleA,
				deletedID: staleB,
			},
		}
		st.onCAS = func(wid uuid.UUID, attempt int) {
			if attempt == 1 {
				if wid == clearedID {
					st.current[wid] = nil
				} else {
					delete(st.current, wid)
				}
			}
		}

		updated, err := resealWorkerCAKeys(t.Context(), st, newSigner)
		if err != nil {
			t.Fatalf("resealWorkerCAKeys failed: %v", err)
		}
		if updated != 0 {
			t.Fatalf("updated = %d, want 0", updated)
		}
		if st.current[clearedID] != nil {
			t.Fatal("cleared CA key was resurrected by reseal")
		}
		if _, exists := st.current[deletedID]; exists {
			t.Fatal("deleted worker CA key was resurrected by reseal")
		}
	})
}
