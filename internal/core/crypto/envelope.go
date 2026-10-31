package crypto

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/protobuf/types/known/emptypb"

	cryptov1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/crypto/v1"
)

// Sealer is the envelope encryption other modules depend on. The associated data binds a sealed value to its owner
// (see AssociatedData); Open fails unless it receives the same associated data that Seal did.
type Sealer interface {
	Seal(ctx context.Context, plaintext, associatedData []byte) ([]byte, error)
	Open(ctx context.Context, sealed, associatedData []byte) ([]byte, error)
}

type Config struct {
	// DEKCacheTTL bounds how long an unwrapped DEK stays in memory; zero disables the cache.
	DEKCacheTTL time.Duration
}

type Option func(*Envelope)

func WithClock(now func() time.Time) Option {
	return func(e *Envelope) { e.now = now }
}

// ProviderHealth is the outcome of the most recent KeyProvider call. It is reported only: once keys are loaded,
// an unhealthy provider never makes the process unready, because cached DEKs keep serving.
type ProviderHealth struct {
	Healthy   bool
	CheckedAt time.Time
	Error     string
}

// Envelope seals every value with a fresh AES-256-GCM data key (DEK) that the KeyProvider wraps with its KEK.
type Envelope struct {
	provider cryptov1.KeyProviderClient
	now      func() time.Time
	cache    *dekCache
	metrics  *metrics

	mu         sync.Mutex
	keysLoaded bool
	health     ProviderHealth
}

var _ Sealer = (*Envelope)(nil)

// New takes the KeyProvider client as handed out by the plugin framework, already wrapped with its call policy.
func New(provider cryptov1.KeyProviderClient, config Config, registerer prometheus.Registerer, options ...Option) (*Envelope, error) {
	if provider == nil {
		return nil, errors.New("crypto: nil key provider client")
	}
	if config.DEKCacheTTL < 0 {
		return nil, fmt.Errorf("crypto: dekCacheTTL %s must not be negative", config.DEKCacheTTL)
	}
	e := &Envelope{provider: provider, now: time.Now, cache: newDEKCache(config.DEKCacheTTL)}
	for _, option := range options {
		option(e)
	}
	m, err := newMetrics(registerer, e)
	if err != nil {
		return nil, err
	}
	e.metrics = m
	return e, nil
}

// LoadKeys is the startup key check: it must succeed before the process reports ready. It proves that the provider
// answers and that a generated DEK unwraps to itself.
func (e *Envelope) LoadKeys(ctx context.Context) error {
	descriptor, err := e.provider.Describe(ctx, &emptypb.Empty{})
	if err := e.observe(ctx, "describe", err); err != nil {
		return err
	}
	if descriptor.GetCurrentKekVersion() == "" {
		return errors.New("crypto: key provider describe returned no current KEK version")
	}
	dataKey, err := e.generateDataKey(ctx)
	if err != nil {
		return err
	}
	defer clear(dataKey.GetPlaintext())
	unwrapped, err := e.unwrap(ctx, dataKey.GetKekVersion(), dataKey.GetCiphertext())
	if err != nil {
		return err
	}
	defer clear(unwrapped)
	if subtle.ConstantTimeCompare(unwrapped, dataKey.GetPlaintext()) != 1 {
		return errors.New("crypto: key provider decrypt did not return the data key it generated")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.keysLoaded = true
	return nil
}

// Ready reports whether LoadKeys has succeeded; provider health after that point does not affect it.
func (e *Envelope) Ready() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.keysLoaded {
		return ErrKeysNotLoaded
	}
	return nil
}

func (e *Envelope) ProviderHealth() ProviderHealth {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.health
}

// CheckProvider refreshes ProviderHealth with a Describe call.
func (e *Envelope) CheckProvider(ctx context.Context) error {
	_, err := e.provider.Describe(ctx, &emptypb.Empty{})
	return e.observe(ctx, "describe", err)
}

func (e *Envelope) Seal(ctx context.Context, plaintext, associatedData []byte) ([]byte, error) {
	if len(associatedData) == 0 {
		return nil, ErrNoAssociatedData
	}
	sealed, err := e.seal(ctx, plaintext, associatedData)
	if err != nil {
		e.metrics.failed(operationSeal, err)
		return nil, err
	}
	return sealed, nil
}

func (e *Envelope) seal(ctx context.Context, plaintext, associatedData []byte) ([]byte, error) {
	dataKey, err := e.generateDataKey(ctx)
	if err != nil {
		return nil, err
	}
	aead, err := newAEAD(dataKey.GetPlaintext())
	clear(dataKey.GetPlaintext())
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("crypto: read nonce: %w", err)
	}
	header, err := encodeHeader(dataKey.GetKekVersion(), dataKey.GetCiphertext(), nonce, len(plaintext)+tagSize)
	if err != nil {
		return nil, err
	}
	sealed := aead.Seal(header, nonce, plaintext, additionalData(header, associatedData))
	e.cache.put(dekCacheKey{kekVersion: dataKey.GetKekVersion(), wrappedDEK: string(dataKey.GetCiphertext())}, aead, e.now())
	return sealed, nil
}

func (e *Envelope) Open(ctx context.Context, sealed, associatedData []byte) ([]byte, error) {
	if len(associatedData) == 0 {
		return nil, ErrNoAssociatedData
	}
	plaintext, err := e.open(ctx, sealed, associatedData)
	if err != nil {
		e.metrics.failed(operationOpen, err)
		return nil, err
	}
	return plaintext, nil
}

func (e *Envelope) open(ctx context.Context, sealed, associatedData []byte) ([]byte, error) {
	value, err := parseSealed(sealed)
	if err != nil {
		return nil, err
	}
	aead, err := e.dataKeyCipher(ctx, value.kekVersion, value.wrappedDEK)
	if err != nil {
		return nil, err
	}
	plaintext, err := aead.Open(nil, value.nonce, value.ciphertext, additionalData(value.header, associatedData))
	if err != nil {
		return nil, ErrIntegrity
	}
	return plaintext, nil
}

// dataKeyCipher serves a cached DEK first, so Open keeps working while the provider is down until the entry expires.
func (e *Envelope) dataKeyCipher(ctx context.Context, kekVersion string, wrappedDEK []byte) (cipher.AEAD, error) {
	key := dekCacheKey{kekVersion: kekVersion, wrappedDEK: string(wrappedDEK)}
	if aead, ok := e.cache.get(key, e.now()); ok {
		return aead, nil
	}
	dataKey, err := e.unwrap(ctx, kekVersion, wrappedDEK)
	if err != nil {
		return nil, err
	}
	aead, err := newAEAD(dataKey)
	clear(dataKey)
	if err != nil {
		return nil, err
	}
	e.cache.put(key, aead, e.now())
	return aead, nil
}

func (e *Envelope) generateDataKey(ctx context.Context) (*cryptov1.DataKey, error) {
	dataKey, err := e.provider.GenerateDataKey(ctx, &cryptov1.GenerateDataKeyRequest{})
	if err := e.observe(ctx, "generate data key", err); err != nil {
		return nil, err
	}
	if len(dataKey.GetPlaintext()) != dataKeySize {
		clear(dataKey.GetPlaintext())
		return nil, fmt.Errorf("crypto: key provider generated a %d-byte data key, want %d", len(dataKey.GetPlaintext()), dataKeySize)
	}
	if dataKey.GetKekVersion() == "" || len(dataKey.GetCiphertext()) == 0 {
		clear(dataKey.GetPlaintext())
		return nil, errors.New("crypto: key provider generated a data key without KEK version or wrapped form")
	}
	return dataKey, nil
}

func (e *Envelope) unwrap(ctx context.Context, kekVersion string, wrappedDEK []byte) ([]byte, error) {
	response, err := e.provider.Decrypt(ctx, &cryptov1.DecryptRequest{Ciphertext: wrappedDEK, KekVersion: kekVersion})
	if err := e.observe(ctx, "decrypt", err); err != nil {
		return nil, err
	}
	if len(response.GetPlaintext()) != dataKeySize {
		clear(response.GetPlaintext())
		return nil, fmt.Errorf("crypto: key provider decrypted a %d-byte data key, want %d", len(response.GetPlaintext()), dataKeySize)
	}
	return response.GetPlaintext(), nil
}

// observe records provider health from a call outcome. A call cut short by the caller's own context says nothing
// about the provider; a provider that answers with an application error is reachable and therefore healthy.
func (e *Envelope) observe(ctx context.Context, op string, err error) error {
	if err != nil && ctx.Err() != nil {
		return fmt.Errorf("crypto: key provider %s: %w", op, err)
	}
	health := ProviderHealth{Healthy: err == nil || !isUnavailable(err), CheckedAt: e.now()}
	if err != nil {
		err = providerError(op, err)
		health.Error = err.Error()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.health = health
	return err
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("crypto: data key cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("crypto: data key cipher: %w", err)
	}
	return aead, nil
}
