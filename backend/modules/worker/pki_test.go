package worker

import (
	"crypto/x509"
	"encoding/pem"
	"testing"
	"time"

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
