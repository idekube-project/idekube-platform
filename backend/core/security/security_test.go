package security

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPasswordsVerify(t *testing.T) {
	passwords := NewPasswords(DefaultArgon2)
	hash := must(passwords.Hash(t.Context(), "admin-password"))
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=65536,t=3,p=4$") {
		t.Fatalf("unexpected hash %s", hash)
	}
	if !verified(t, passwords, "admin-password", hash) || verified(t, passwords, "wrong", hash) {
		t.Fatal("verification is wrong")
	}
	// Made by argon2-cffi, as the Python implementation stored them.
	legacy := "$argon2id$v=19$m=65536,t=3,p=4$CHVuhW/q1RlR0G/K+678gg$/fU7P3qMCUO3qS5vqj0y8AXlz3tWQp2p+f0Xb5Pdul0"
	if !verified(t, passwords, "admin-password", legacy) {
		t.Fatal("an argon2-cffi hash does not verify")
	}
	// Whatever their cost.
	if cheap := must(NewPasswords(Argon2{Time: 1, MemoryKiB: 64, Threads: 1}).Hash(t.Context(), "x")); !verified(t, passwords, "x", cheap) {
		t.Fatal("a hash of another cost does not verify")
	}
	for _, malformed := range []string{"", "plain", "$argon2i$v=19$m=65536,t=3,p=4$x$y", "$argon2id$v=19$m=x$a$b"} {
		if verified(t, passwords, "admin-password", malformed) {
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

func must(hash string, err error) string {
	if err != nil {
		panic(err)
	}
	return hash
}

func verified(t *testing.T, passwords *Passwords, password, hash string) bool {
	t.Helper()
	ok, err := passwords.Verify(t.Context(), password, hash)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestAHashWaitsNoLongerThanItsCaller(t *testing.T) {
	passwords := NewPasswords(Argon2{Time: 1, MemoryKiB: 64, Threads: 1})
	// Every slot is taken.
	passwords.slots <- struct{}{}
	passwords.slots <- struct{}{}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := passwords.Hash(ctx, "x"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
}

func TestAReplacedKeyStillReadsWhatItWrote(t *testing.T) {
	old := NewSigner("old-secret")
	token := old.Encode("access", "alice", time.Minute)
	sealed := old.Seal([]byte("totp seed"))
	// Values from before keys had ids: nonce and ciphertext alone.
	legacy := old.keys[0].aead.Seal(nil, make([]byte, 12), []byte("legacy"), nil)
	legacy = append(make([]byte, 12), legacy...)

	rotated := NewSigner("new-secret", "old-secret")
	if subject, err := rotated.Decode("access", token); err != nil || subject != "alice" {
		t.Errorf("token: %q, %v", subject, err)
	}
	if plain, err := rotated.Open(sealed); err != nil || string(plain) != "totp seed" {
		t.Errorf("sealed: %q, %v", plain, err)
	}
	if plain, err := rotated.Open(legacy); err != nil || string(plain) != "legacy" {
		t.Errorf("legacy: %q, %v", plain, err)
	}
	// What the new key writes, the old one alone does not read.
	if _, err := old.Open(rotated.Seal([]byte("x"))); err == nil {
		t.Error("the old key opened what the new one sealed")
	}
	if _, err := old.Decode("access", rotated.Encode("access", "alice", time.Minute)); err == nil {
		t.Error("the old key accepted a token of the new one")
	}
	// Once dropped, a key's tokens are refused.
	if _, err := NewSigner("new-secret").Decode("access", token); err == nil {
		t.Error("a dropped key's token was accepted")
	}
}

func TestSignerStaleAndReseal(t *testing.T) {
	old := NewSigner("old-secret")
	oldSealed := old.Seal([]byte("secret-value"))
	legacy := old.keys[0].aead.Seal(nil, make([]byte, 12), []byte("legacy-value"), nil)
	legacy = append(make([]byte, 12), legacy...)

	rotated := NewSigner("new-secret", "old-secret")
	currentSealed := rotated.Seal([]byte("fresh-value"))

	if rotated.Stale(currentSealed) {
		t.Fatal("value sealed with current key must not be stale")
	}
	if !rotated.Stale(oldSealed) {
		t.Fatal("value sealed with previous key must be stale")
	}
	if !rotated.Stale(legacy) {
		t.Fatal("legacy unversioned value must be stale")
	}
	if rotated.Stale(nil) || rotated.Stale([]byte{}) {
		t.Fatal("empty value must not be stale")
	}
	tampered := append([]byte(nil), oldSealed...)
	tampered[len(tampered)-1] ^= 1
	if rotated.Stale(tampered) {
		t.Fatal("tampered ciphertext must not be reported as stale")
	}
	unknown := NewSigner("unrelated-key").Seal([]byte("x"))
	if rotated.Stale(unknown) {
		t.Fatal("ciphertext from unknown key must not be reported as stale")
	}

	// Reseal is a no-op on current and empty values, and upgrades stale/legacy ones.
	got, changed, err := rotated.Reseal(currentSealed)
	if err != nil || changed || string(got) != string(currentSealed) {
		t.Fatalf("Reseal(current) = (%v, %v, %v)", got, changed, err)
	}
	if _, changed, err := rotated.Reseal(nil); err != nil || changed {
		t.Fatalf("Reseal(nil) = (%v, %v)", changed, err)
	}
	resealed, changed, err := rotated.Reseal(oldSealed)
	if err != nil || !changed {
		t.Fatalf("Reseal(old) = (%v, %v)", changed, err)
	}
	if rotated.Stale(resealed) {
		t.Fatal("resealed value must no longer be stale")
	}
	// After dropping the old key, the resealed value still opens.
	onlyNew := NewSigner("new-secret")
	plain, err := onlyNew.Open(resealed)
	if err != nil || string(plain) != "secret-value" {
		t.Fatalf("onlyNew.Open(resealed) = (%q, %v)", plain, err)
	}
	resealedLegacy, changed, err := rotated.Reseal(legacy)
	if err != nil || !changed || rotated.Stale(resealedLegacy) {
		t.Fatalf("Reseal(legacy) failed: changed=%v err=%v stale=%v", changed, err, rotated.Stale(resealedLegacy))
	}
	if _, _, err := rotated.Reseal(tampered); err == nil {
		t.Fatal("Reseal(tampered) must return an error")
	}
}

func TestClaimsRoundTripCredentialsVersionAndImpersonator(t *testing.T) {
	signer := NewSigner("secret")

	// Zero credentials_version must serialize and decode as non-nil &0, distinct from legacy nil.
	zero := int64(0)
	impVer := int64(3)
	tok := signer.EncodeClaims("access", Claims{
		Subject:            "target-user",
		Session:            "imp-session",
		CredentialsVersion: &zero,
		Actor: &Actor{
			Subject:            "admin-user",
			Username:           "admin",
			Until:              time.Now().Add(time.Hour).Unix(),
			Session:            "admin-parent-session",
			CredentialsVersion: &impVer,
		},
	}, time.Minute)
	got, err := signer.DecodeClaims("access", tok)
	if err != nil {
		t.Fatalf("DecodeClaims: %v", err)
	}
	if got.CredentialsVersion == nil || *got.CredentialsVersion != 0 {
		t.Fatalf("CredentialsVersion = %v, want &0", got.CredentialsVersion)
	}
	if got.Actor == nil || got.Actor.Session != "admin-parent-session" ||
		got.Actor.CredentialsVersion == nil || *got.Actor.CredentialsVersion != 3 {
		t.Fatalf("Actor = %+v, want Session=admin-parent-session CredentialsVersion=&3", got.Actor)
	}

	// Omitted credentials_version decodes as nil (pre-upgrade token).
	legacyTok := signer.EncodeClaims("access", Claims{Subject: "alice", Session: "s1"}, time.Minute)
	legacy, err := signer.DecodeClaims("access", legacyTok)
	if err != nil {
		t.Fatalf("DecodeClaims legacy: %v", err)
	}
	if legacy.CredentialsVersion != nil {
		t.Fatalf("legacy CredentialsVersion = %v, want nil", legacy.CredentialsVersion)
	}
}

func TestSignerIgnoresBlankRotationKeys(t *testing.T) {
	signer := NewSigner("current", "", "  ", "previous")
	if len(signer.keys) != 2 || string(signer.keys[1].secret) != "previous" {
		t.Fatal("unexpected signer key ring")
	}
}
