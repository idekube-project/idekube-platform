package security

import (
	"strings"
	"testing"
	"time"
)

func TestPasswordsVerify(t *testing.T) {
	passwords := NewPasswords(DefaultArgon2)
	hash := passwords.Hash("admin-password")
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=65536,t=3,p=4$") {
		t.Fatalf("unexpected hash %s", hash)
	}
	if !passwords.Verify("admin-password", hash) || passwords.Verify("wrong", hash) {
		t.Fatal("verification is wrong")
	}
	// Made by argon2-cffi, as the Python implementation stored them.
	legacy := "$argon2id$v=19$m=65536,t=3,p=4$CHVuhW/q1RlR0G/K+678gg$/fU7P3qMCUO3qS5vqj0y8AXlz3tWQp2p+f0Xb5Pdul0"
	if !passwords.Verify("admin-password", legacy) {
		t.Fatal("an argon2-cffi hash does not verify")
	}
	// Whatever their cost.
	if cheap := NewPasswords(Argon2{Time: 1, MemoryKiB: 64, Threads: 1}).Hash("x"); !passwords.Verify("x", cheap) {
		t.Fatal("a hash of another cost does not verify")
	}
	for _, malformed := range []string{"", "plain", "$argon2i$v=19$m=65536,t=3,p=4$x$y", "$argon2id$v=19$m=x$a$b"} {
		if passwords.Verify("admin-password", malformed) {
			t.Fatalf("%q verified", malformed)
		}
	}
}

func TestTokensAreBoundToTheirAudience(t *testing.T) {
	signer := NewSigner("secret")
	token := signer.Encode("access", "alice", time.Minute)
	if subject, err := signer.Decode("access", token); err != nil || subject != "alice" {
		t.Fatalf("got %q, %v", subject, err)
	}
	if _, err := signer.Decode("ws:abc", token); err == nil {
		t.Fatal("a token for another audience was accepted")
	}
	if _, err := NewSigner("other").Decode("access", token); err == nil {
		t.Fatal("a token signed with another key was accepted")
	}
	if _, err := signer.Decode("access", signer.Encode("access", "alice", -time.Second)); err == nil {
		t.Fatal("an expired token was accepted")
	}
}

func TestShortIDsAreDNSLabels(t *testing.T) {
	for range 100 {
		id := ShortID()
		if len(id) != 10 || strings.Trim(id, idAlphabet) != "" {
			t.Fatalf("bad id %q", id)
		}
	}
}

func TestSealedSecretsOpenOnlyWithTheirKey(t *testing.T) {
	signer := NewSigner("secret")
	sealed := signer.Seal([]byte("seed"))
	opened, err := signer.Open(sealed)
	if err != nil || string(opened) != "seed" {
		t.Fatalf("got %q, %v", opened, err)
	}
	if _, err := NewSigner("other").Open(sealed); err == nil {
		t.Fatal("another key opened it")
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := signer.Open(sealed); err == nil {
		t.Fatal("a tampered value opened")
	}
}
