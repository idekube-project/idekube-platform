package crypto

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

const testTTL = time.Hour

func mustSeal(t *testing.T, e *Envelope, plaintext, associatedData []byte) []byte {
	t.Helper()
	sealed, err := e.Seal(context.Background(), plaintext, associatedData)
	if err != nil {
		t.Fatalf("Seal() error = %v", err)
	}
	return sealed
}

func mustOpen(t *testing.T, e *Envelope, sealed, associatedData, want []byte) {
	t.Helper()
	got, err := e.Open(context.Background(), sealed, associatedData)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("Open() = %q, want %q", got, want)
	}
}

func TestSealOpenRoundTrip(t *testing.T) {
	envelope, _ := newTestEnvelope(t, newFakeProvider(t), testTTL, newFakeClock())
	owner := AssociatedData("users", "password_hash", "01jbx5d5a0000000000000000a")
	for _, plaintext := range [][]byte{{}, []byte("s"), []byte("hunter2"), bytes.Repeat([]byte{0xa5}, 1<<16)} {
		sealed := mustSeal(t, envelope, plaintext, owner)
		mustOpen(t, envelope, sealed, owner, plaintext)
	}
}

func TestSealUsesFreshDataKeyAndNoncePerValue(t *testing.T) {
	provider := newFakeProvider(t)
	envelope, _ := newTestEnvelope(t, provider, testTTL, newFakeClock())
	owner := AssociatedData("t", "c", "r")
	first, err := parseSealed(mustSeal(t, envelope, []byte("same"), owner))
	if err != nil {
		t.Fatal(err)
	}
	second, err := parseSealed(mustSeal(t, envelope, []byte("same"), owner))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first.wrappedDEK, second.wrappedDEK) || bytes.Equal(first.nonce, second.nonce) || bytes.Equal(first.ciphertext, second.ciphertext) {
		t.Fatal("two seals of the same plaintext share a data key, nonce, or ciphertext")
	}
	if got := provider.callCount("GenerateDataKey"); got != 2 {
		t.Fatalf("GenerateDataKey calls = %d, want one per sealed value", got)
	}
}

// AC-NFR-SEC-002, INV-OBS-007: neither the secret nor the plaintext data key appears in the sealed value or in errors.
func TestSealedValueNeverContainsPlaintextOrDataKey(t *testing.T) {
	provider := newFakeProvider(t)
	envelope, _ := newTestEnvelope(t, provider, testTTL, newFakeClock())
	sentinel := []byte("IDEKUBE-SENTINEL-6f1c2a-db-password")
	owner := AssociatedData("secrets", "value", "01jbx5d5a0000000000000000b")
	sealed := mustSeal(t, envelope, sentinel, owner)
	if bytes.Contains(sealed, sentinel) {
		t.Fatal("sealed value contains the plaintext")
	}
	issued := provider.issuedKeys()
	if len(issued) != 1 {
		t.Fatalf("provider issued %d data keys, want 1", len(issued))
	}
	if bytes.Contains(sealed, issued[0]) {
		t.Fatal("sealed value contains the plaintext data key")
	}
	if _, err := envelope.Open(context.Background(), sealed, AssociatedData("secrets", "value", "other")); err == nil || strings.Contains(err.Error(), string(sentinel)) {
		t.Fatalf("Open() with another owner error = %v, want a failure that does not echo the secret", err)
	}
}

func TestDataKeysAreZeroedAfterUse(t *testing.T) {
	provider := newFakeProvider(t)
	sealer, _ := newTestEnvelope(t, provider, testTTL, newFakeClock())
	opener, _ := newTestEnvelope(t, provider, 0, newFakeClock())
	owner := AssociatedData("t", "c", "r")
	if err := opener.LoadKeys(context.Background()); err != nil {
		t.Fatal(err)
	}
	sealed := mustSeal(t, sealer, []byte("secret"), owner)
	mustOpen(t, opener, sealed, owner, []byte("secret"))
	keys := provider.handedOutKeys()
	if len(keys) < 4 {
		t.Fatalf("provider handed out %d data keys, want load-keys pair, seal, and open", len(keys))
	}
	for i, key := range keys {
		if bytes.Count(key, []byte{0}) != len(key) {
			t.Fatalf("plaintext data key %d returned by the provider was not zeroed", i)
		}
	}
}

func TestOpenRejectsEverySingleByteTamper(t *testing.T) {
	envelope, _ := newTestEnvelope(t, newFakeProvider(t), testTTL, newFakeClock())
	owner := AssociatedData("t", "c", "r")
	secret := []byte("tamper-evident secret")
	sealed := mustSeal(t, envelope, secret, owner)
	for i := range sealed {
		tampered := bytes.Clone(sealed)
		tampered[i] ^= 0x01
		if got, err := envelope.Open(context.Background(), tampered, owner); err == nil {
			t.Fatalf("Open() with byte %d flipped = %q, want an error", i, got)
		}
	}
	value, err := parseSealed(sealed)
	if err != nil {
		t.Fatal(err)
	}
	ciphertextByte := len(sealed) - len(value.ciphertext)
	tampered := bytes.Clone(sealed)
	tampered[ciphertextByte] ^= 0x80
	if _, err := envelope.Open(context.Background(), tampered, owner); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("Open() with tampered ciphertext error = %v, want ErrIntegrity", err)
	}
	for _, malformed := range [][]byte{nil, sealed[:1], sealed[:len(value.header)], append([]byte{2}, sealed[1:]...)} {
		if _, err := envelope.Open(context.Background(), malformed, owner); !errors.Is(err, ErrMalformed) {
			t.Fatalf("Open(%d bytes) error = %v, want ErrMalformed", len(malformed), err)
		}
	}
	if _, err := envelope.Open(context.Background(), append(bytes.Clone(sealed), 0), owner); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("Open() with an appended byte error = %v, want ErrIntegrity", err)
	}
}

func TestOpenRejectsValueSwappedBetweenOwners(t *testing.T) {
	envelope, _ := newTestEnvelope(t, newFakeProvider(t), testTTL, newFakeClock())
	ownerA := AssociatedData("scm_tokens", "access_token", "01jbx5d5a0000000000000000a")
	ownerB := AssociatedData("scm_tokens", "access_token", "01jbx5d5a0000000000000000b")
	otherColumn := AssociatedData("scm_tokens", "refresh_token", "01jbx5d5a0000000000000000a")
	sealedA := mustSeal(t, envelope, []byte("token of A"), ownerA)
	sealedB := mustSeal(t, envelope, []byte("token of B"), ownerB)
	for name, attempt := range map[string]struct{ sealed, owner []byte }{
		"A's value under B": {sealedA, ownerB},
		"B's value under A": {sealedB, ownerA},
		"other column":      {sealedA, otherColumn},
	} {
		if _, err := envelope.Open(context.Background(), attempt.sealed, attempt.owner); !errors.Is(err, ErrIntegrity) {
			t.Fatalf("%s: Open() error = %v, want ErrIntegrity", name, err)
		}
	}
	if _, err := envelope.Open(context.Background(), sealedA, nil); !errors.Is(err, ErrNoAssociatedData) {
		t.Fatalf("Open() without associated data error = %v, want ErrNoAssociatedData", err)
	}
	if _, err := envelope.Seal(context.Background(), []byte("x"), nil); !errors.Is(err, ErrNoAssociatedData) {
		t.Fatalf("Seal() without associated data error = %v, want ErrNoAssociatedData", err)
	}
}

func TestAssociatedDataIsUnambiguous(t *testing.T) {
	encodings := map[string][]string{}
	for _, parts := range [][]string{{"ab", "c"}, {"a", "bc"}, {"a", "b", "c"}, {"abc"}, {"a", ""}, {"a"}, {"", "a"}} {
		key := string(AssociatedData(parts...))
		if previous, ok := encodings[key]; ok {
			t.Fatalf("AssociatedData(%q) and AssociatedData(%q) encode alike", previous, parts)
		}
		encodings[key] = parts
	}
}

// AC-NFR-SEC-002: after a KEK rotation old values stay readable and new values use the new KEK version.
func TestKEKRotationKeepsOldDataReadable(t *testing.T) {
	provider := newFakeProvider(t)
	envelope, _ := newTestEnvelope(t, provider, 0, newFakeClock())
	owner := AssociatedData("t", "c", "r")
	oldSealed := mustSeal(t, envelope, []byte("before rotation"), owner)
	oldValue, err := parseSealed(oldSealed)
	if err != nil {
		t.Fatal(err)
	}
	newVersion := provider.mustRotate(t)
	if newVersion == oldValue.kekVersion {
		t.Fatalf("rotation kept KEK version %q", newVersion)
	}
	newSealed := mustSeal(t, envelope, []byte("after rotation"), owner)
	newValue, err := parseSealed(newSealed)
	if err != nil {
		t.Fatal(err)
	}
	if newValue.kekVersion != newVersion {
		t.Fatalf("value sealed after rotation uses KEK version %q, want %q", newValue.kekVersion, newVersion)
	}
	decrypts := provider.callCount("Decrypt")
	mustOpen(t, envelope, oldSealed, owner, []byte("before rotation"))
	mustOpen(t, envelope, newSealed, owner, []byte("after rotation"))
	if got := provider.callCount("Decrypt") - decrypts; got != 2 {
		t.Fatalf("Decrypt calls = %d, want both values unwrapped by the provider", got)
	}
}

// AC-NFR-SEC-002, FS-047: cached data keys keep Open working during an outage until they expire; uncached ones fail clearly.
func TestOpenDuringKeyProviderOutage(t *testing.T) {
	provider := newFakeProvider(t)
	clock := newFakeClock()
	envelope, registry := newTestEnvelope(t, provider, testTTL, clock)
	other, _ := newTestEnvelope(t, provider, testTTL, clock)
	owner := AssociatedData("t", "c", "r")
	cached := mustSeal(t, envelope, []byte("cached"), owner)
	uncached := mustSeal(t, other, []byte("uncached"), owner)

	provider.setUnavailable(true)
	decrypts := provider.callCount("Decrypt")
	clock.Advance(testTTL - time.Nanosecond)
	mustOpen(t, envelope, cached, owner, []byte("cached"))
	if provider.callCount("Decrypt") != decrypts {
		t.Fatal("Open() of a cached data key called the provider")
	}
	if _, err := envelope.Open(context.Background(), uncached, owner); !errors.Is(err, ErrKeyProviderUnavailable) {
		t.Fatalf("Open() of an uncached value during the outage error = %v, want ErrKeyProviderUnavailable", err)
	}
	if _, err := envelope.Seal(context.Background(), []byte("new"), owner); !errors.Is(err, ErrKeyProviderUnavailable) {
		t.Fatalf("Seal() during the outage error = %v, want ErrKeyProviderUnavailable", err)
	}
	clock.Advance(time.Nanosecond)
	if _, err := envelope.Open(context.Background(), cached, owner); !errors.Is(err, ErrKeyProviderUnavailable) {
		t.Fatalf("Open() of an expired cache entry during the outage error = %v, want ErrKeyProviderUnavailable", err)
	}
	if got := metricValue(t, registry, "idekube_crypto_operation_failures_total", map[string]string{"operation": "open", "reason": "provider_unavailable"}); got != 2 {
		t.Fatalf("open failures with reason provider_unavailable = %v, want 2", got)
	}

	provider.setUnavailable(false)
	mustOpen(t, envelope, cached, owner, []byte("cached"))
	mustOpen(t, envelope, uncached, owner, []byte("uncached"))
}

func TestCacheHitsDoNotExtendEntryLifetime(t *testing.T) {
	provider := newFakeProvider(t)
	clock := newFakeClock()
	envelope, _ := newTestEnvelope(t, provider, testTTL, clock)
	owner := AssociatedData("t", "c", "r")
	sealed := mustSeal(t, envelope, []byte("v"), owner)
	provider.setUnavailable(true)
	for range 3 {
		clock.Advance(testTTL / 4)
		mustOpen(t, envelope, sealed, owner, []byte("v"))
	}
	clock.Advance(testTTL / 4)
	if _, err := envelope.Open(context.Background(), sealed, owner); !errors.Is(err, ErrKeyProviderUnavailable) {
		t.Fatalf("Open() after ttl despite hits error = %v, want ErrKeyProviderUnavailable", err)
	}
}

func TestZeroTTLDisablesCache(t *testing.T) {
	provider := newFakeProvider(t)
	envelope, registry := newTestEnvelope(t, provider, 0, newFakeClock())
	owner := AssociatedData("t", "c", "r")
	sealed := mustSeal(t, envelope, []byte("v"), owner)
	for want := 1; want <= 2; want++ {
		mustOpen(t, envelope, sealed, owner, []byte("v"))
		if got := provider.callCount("Decrypt"); got != want {
			t.Fatalf("Decrypt calls = %d, want %d", got, want)
		}
	}
	if got := metricValue(t, registry, "idekube_crypto_dek_cache_entries", nil); got != 0 {
		t.Fatalf("cache entries = %v, want 0", got)
	}
}

func TestCacheDropsExpiredEntries(t *testing.T) {
	provider := newFakeProvider(t)
	clock := newFakeClock()
	envelope, registry := newTestEnvelope(t, provider, testTTL, clock)
	owner := AssociatedData("t", "c", "r")
	for range 3 {
		mustSeal(t, envelope, []byte("v"), owner)
	}
	if got := metricValue(t, registry, "idekube_crypto_dek_cache_entries", nil); got != 3 {
		t.Fatalf("cache entries = %v, want 3", got)
	}
	clock.Advance(testTTL)
	mustSeal(t, envelope, []byte("v"), owner)
	if got := metricValue(t, registry, "idekube_crypto_dek_cache_entries", nil); got != 1 {
		t.Fatalf("cache entries after expiry = %v, want only the fresh one", got)
	}
}

// AC-NFR-SEC-002: a process is ready only after its keys are loaded; afterwards provider health is reported, never a reason to become unready.
func TestReadinessFollowsKeysLoadedNotProviderHealth(t *testing.T) {
	provider := newFakeProvider(t)
	envelope, registry := newTestEnvelope(t, provider, testTTL, newFakeClock())
	gauges := func() (float64, float64) {
		return metricValue(t, registry, "idekube_crypto_keys_loaded", nil), metricValue(t, registry, "idekube_crypto_key_provider_healthy", nil)
	}
	if err := envelope.Ready(); !errors.Is(err, ErrKeysNotLoaded) {
		t.Fatalf("Ready() before LoadKeys = %v, want ErrKeysNotLoaded", err)
	}

	provider.setUnavailable(true)
	if err := envelope.LoadKeys(context.Background()); !errors.Is(err, ErrKeyProviderUnavailable) {
		t.Fatalf("LoadKeys() during an outage = %v, want ErrKeyProviderUnavailable", err)
	}
	if err := envelope.Ready(); !errors.Is(err, ErrKeysNotLoaded) {
		t.Fatalf("Ready() after a failed LoadKeys = %v, want ErrKeysNotLoaded (fail closed)", err)
	}
	if health := envelope.ProviderHealth(); health.Healthy || health.Error == "" || health.CheckedAt.IsZero() {
		t.Fatalf("ProviderHealth() during an outage = %+v, want unhealthy with an error", health)
	}

	provider.setUnavailable(false)
	if err := envelope.LoadKeys(context.Background()); err != nil {
		t.Fatalf("LoadKeys() error = %v", err)
	}
	if err := envelope.Ready(); err != nil {
		t.Fatalf("Ready() after LoadKeys = %v", err)
	}
	if loaded, healthy := gauges(); loaded != 1 || healthy != 1 {
		t.Fatalf("keys_loaded, key_provider_healthy = %v, %v, want 1, 1", loaded, healthy)
	}

	provider.setUnavailable(true)
	if err := envelope.CheckProvider(context.Background()); !errors.Is(err, ErrKeyProviderUnavailable) {
		t.Fatalf("CheckProvider() during an outage = %v, want ErrKeyProviderUnavailable", err)
	}
	if err := envelope.Ready(); err != nil {
		t.Fatalf("Ready() of a loaded process during an outage = %v, want nil", err)
	}
	if loaded, healthy := gauges(); loaded != 1 || healthy != 0 {
		t.Fatalf("keys_loaded, key_provider_healthy = %v, %v, want 1, 0", loaded, healthy)
	}

	provider.setUnavailable(false)
	if err := envelope.CheckProvider(context.Background()); err != nil {
		t.Fatalf("CheckProvider() after recovery = %v", err)
	}
	if health := envelope.ProviderHealth(); !health.Healthy || health.Error != "" {
		t.Fatalf("ProviderHealth() after recovery = %+v, want healthy", health)
	}
}

func TestLoadKeysRejectsInconsistentProvider(t *testing.T) {
	for name, breakProvider := range map[string]func(*fakeProvider){
		"no current KEK version":     func(p *fakeProvider) { p.noCurrentVersion = true },
		"short data key":             func(p *fakeProvider) { p.dataKeySize = 16 },
		"decrypt returns other key":  func(p *fakeProvider) { p.decryptMismatch = true },
		"current KEK version absent": func(p *fakeProvider) { p.current = "missing" },
	} {
		t.Run(name, func(t *testing.T) {
			provider := newFakeProvider(t)
			breakProvider(provider)
			envelope, _ := newTestEnvelope(t, provider, testTTL, newFakeClock())
			if err := envelope.LoadKeys(context.Background()); err == nil {
				t.Fatal("LoadKeys() succeeded against an inconsistent provider")
			}
			if err := envelope.Ready(); !errors.Is(err, ErrKeysNotLoaded) {
				t.Fatalf("Ready() = %v, want ErrKeysNotLoaded", err)
			}
		})
	}
}

func TestCallerCancellationDoesNotMarkProviderUnhealthy(t *testing.T) {
	provider := newFakeProvider(t)
	envelope, _ := newTestEnvelope(t, provider, testTTL, newFakeClock())
	if err := envelope.CheckProvider(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := envelope.Seal(ctx, []byte("v"), AssociatedData("t")); err == nil || errors.Is(err, ErrKeyProviderUnavailable) {
		t.Fatalf("Seal() with a canceled context error = %v, want a non-availability error", err)
	}
	if !envelope.ProviderHealth().Healthy {
		t.Fatal("a call canceled by the caller marked the provider unhealthy")
	}
}

func TestProviderRejectionIsNotUnavailability(t *testing.T) {
	provider := newFakeProvider(t)
	envelope, registry := newTestEnvelope(t, provider, 0, newFakeClock())
	owner := AssociatedData("t", "c", "r")
	sealed := mustSeal(t, envelope, []byte("v"), owner)
	value, err := parseSealed(sealed)
	if err != nil {
		t.Fatal(err)
	}
	header, err := encodeHeader("unknown-version", value.wrappedDEK, value.nonce, 0)
	if err != nil {
		t.Fatal(err)
	}
	relabelled := append(header, value.ciphertext...)
	_, err = envelope.Open(context.Background(), relabelled, owner)
	if err == nil || errors.Is(err, ErrKeyProviderUnavailable) || errors.Is(err, ErrIntegrity) {
		t.Fatalf("Open() of a value with an unknown KEK version error = %v, want a provider rejection", err)
	}
	if !envelope.ProviderHealth().Healthy {
		t.Fatal("a provider that answered with a rejection was marked unhealthy")
	}
	if got := metricValue(t, registry, "idekube_crypto_operation_failures_total", map[string]string{"operation": "open", "reason": "provider_error"}); got != 1 {
		t.Fatalf("open failures with reason provider_error = %v, want 1", got)
	}
}

func TestConcurrentSealAndOpen(t *testing.T) {
	envelope, _ := newTestEnvelope(t, newFakeProvider(t), testTTL, newFakeClock())
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for worker := range 16 {
		wg.Go(func() {
			owner := AssociatedData("t", "c", fmt.Sprint(worker))
			for i := range 20 {
				plaintext := []byte(fmt.Sprintf("worker %d value %d", worker, i))
				sealed, err := envelope.Seal(context.Background(), plaintext, owner)
				if err != nil {
					errs <- err
					return
				}
				got, err := envelope.Open(context.Background(), sealed, owner)
				if err != nil || !bytes.Equal(got, plaintext) {
					errs <- fmt.Errorf("round trip of %q = %q: %w", plaintext, got, err)
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestNewValidatesArguments(t *testing.T) {
	provider := newFakeProvider(t)
	if _, err := New(nil, Config{DEKCacheTTL: testTTL}, prometheus.NewRegistry()); err == nil {
		t.Fatal("New() accepted a nil provider")
	}
	if _, err := New(provider, Config{DEKCacheTTL: -time.Second}, prometheus.NewRegistry()); err == nil {
		t.Fatal("New() accepted a negative dekCacheTTL")
	}
	if _, err := New(provider, Config{DEKCacheTTL: testTTL}, nil); err == nil {
		t.Fatal("New() accepted a nil registerer")
	}
	registry := prometheus.NewRegistry()
	if _, err := New(provider, Config{DEKCacheTTL: testTTL}, registry); err != nil {
		t.Fatal(err)
	}
	if _, err := New(provider, Config{DEKCacheTTL: testTTL}, registry); err == nil {
		t.Fatal("New() registered a second Envelope's metrics on the same registry")
	}
}
