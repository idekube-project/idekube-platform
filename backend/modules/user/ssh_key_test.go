package user

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
)

func TestParseSSHKey(t *testing.T) {
	t.Parallel()

	edPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshEd, err := ssh.NewPublicKey(edPub)
	if err != nil {
		t.Fatal(err)
	}
	edLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshEd)))

	key, fp, comment, err := ParseSSHKey("  " + edLine + " alice@laptop  \n")
	if err != nil {
		t.Fatalf("ParseSSHKey(ed25519): %v", err)
	}
	if key != edLine {
		t.Fatalf("canonical key = %q, want %q", key, edLine)
	}
	if fp != ssh.FingerprintSHA256(sshEd) {
		t.Fatalf("fingerprint = %q, want %q", fp, ssh.FingerprintSHA256(sshEd))
	}
	if comment != "alice@laptop" {
		t.Fatalf("comment = %q, want alice@laptop", comment)
	}

	ecdsaPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshECDSA, err := ssh.NewPublicKey(&ecdsaPriv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ParseSSHKey(string(ssh.MarshalAuthorizedKey(sshECDSA))); err != nil {
		t.Fatalf("ParseSSHKey(ecdsa-p256): %v", err)
	}

	rsa2048, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	sshRSA2048, err := ssh.NewPublicKey(&rsa2048.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ParseSSHKey(string(ssh.MarshalAuthorizedKey(sshRSA2048))); err != nil {
		t.Fatalf("ParseSSHKey(rsa-2048): %v", err)
	}

	rsa1024, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	sshRSA1024, err := ssh.NewPublicKey(&rsa1024.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	rsa1024Line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshRSA1024)))

	badCases := map[string]string{
		"empty":             "",
		"garbage":           "not-an-ssh-key",
		"command option":    `command="/bin/sh" ` + edLine,
		"permitopen option": `permitopen="127.0.0.1:8080" ` + edLine,
		"env option":        `environment="FOO=bar" ` + edLine,
		"multi-line":        edLine + "\n" + edLine,
		"rsa-1024":          rsa1024Line,
	}
	for name, bad := range badCases {
		_, _, _, err := ParseSSHKey(bad)
		var apiErr *apierr.Error
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusUnprocessableEntity || apiErr.Code != "invalid" {
			t.Errorf("ParseSSHKey(%s) = %v, want 422 invalid", name, err)
		}
	}
}
