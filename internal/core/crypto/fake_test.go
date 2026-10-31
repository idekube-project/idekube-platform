package crypto

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	cryptov1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/crypto/v1"
)

// fakeProvider is an in-memory KeyProvider with real AES-GCM wrapping under versioned KEKs.
type fakeProvider struct {
	mu               sync.Mutex
	keks             map[string]cipher.AEAD
	current          string
	unavailable      bool
	calls            map[string]int
	handedOut        [][]byte
	issued           [][]byte
	dataKeySize      int
	decryptMismatch  bool
	noCurrentVersion bool
}

var _ cryptov1.KeyProviderClient = (*fakeProvider)(nil)

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	p := &fakeProvider{keks: map[string]cipher.AEAD{}, calls: map[string]int{}, dataKeySize: dataKeySize}
	p.mustRotate(t)
	return p
}

func (p *fakeProvider) mustRotate(t *testing.T) string {
	t.Helper()
	response, err := p.Rotate(context.Background(), &cryptov1.RotateRequest{})
	if err != nil {
		t.Fatalf("Rotate() error = %v", err)
	}
	return response.GetKekVersion()
}

func (p *fakeProvider) setUnavailable(unavailable bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.unavailable = unavailable
}

func (p *fakeProvider) callCount(method string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls[method]
}

func (p *fakeProvider) handedOutKeys() [][]byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([][]byte(nil), p.handedOut...)
}

func (p *fakeProvider) issuedKeys() [][]byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([][]byte(nil), p.issued...)
}

func (p *fakeProvider) enter(ctx context.Context, method string) error {
	p.calls[method]++
	if err := ctx.Err(); err != nil {
		return status.FromContextError(err).Err()
	}
	if p.unavailable {
		return status.Error(codes.Unavailable, "fake key provider is down")
	}
	return nil
}

func (p *fakeProvider) Describe(ctx context.Context, _ *emptypb.Empty, _ ...grpc.CallOption) (*cryptov1.KeyProviderDescriptor, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.enter(ctx, "Describe"); err != nil {
		return nil, err
	}
	descriptor := &cryptov1.KeyProviderDescriptor{Name: "fake", CurrentKekVersion: p.current}
	if p.noCurrentVersion {
		descriptor.CurrentKekVersion = ""
	}
	for version := range p.keks {
		descriptor.KekVersions = append(descriptor.KekVersions, version)
	}
	return descriptor, nil
}

func (p *fakeProvider) GenerateDataKey(ctx context.Context, _ *cryptov1.GenerateDataKeyRequest, _ ...grpc.CallOption) (*cryptov1.DataKey, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.enter(ctx, "GenerateDataKey"); err != nil {
		return nil, err
	}
	kek, ok := p.keks[p.current]
	if !ok {
		return nil, status.Errorf(codes.FailedPrecondition, "current KEK version %q is missing", p.current)
	}
	plaintext := make([]byte, p.dataKeySize)
	if _, err := rand.Read(plaintext); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	wrapped := kek.Seal(nonce, nonce, plaintext, []byte(p.current))
	p.handedOut = append(p.handedOut, plaintext)
	p.issued = append(p.issued, bytes.Clone(plaintext))
	return &cryptov1.DataKey{Plaintext: plaintext, Ciphertext: wrapped, KekVersion: p.current}, nil
}

func (p *fakeProvider) Decrypt(ctx context.Context, in *cryptov1.DecryptRequest, _ ...grpc.CallOption) (*cryptov1.DecryptResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.enter(ctx, "Decrypt"); err != nil {
		return nil, err
	}
	kek, ok := p.keks[in.GetKekVersion()]
	if !ok {
		return nil, status.Errorf(codes.NotFound, "unknown KEK version %q", in.GetKekVersion())
	}
	wrapped := in.GetCiphertext()
	if len(wrapped) < nonceSize {
		return nil, status.Error(codes.InvalidArgument, "wrapped data key too short")
	}
	plaintext, err := kek.Open(nil, wrapped[:nonceSize], wrapped[nonceSize:], []byte(in.GetKekVersion()))
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "wrapped data key failed authentication")
	}
	if p.decryptMismatch {
		plaintext[0] ^= 0xff
	}
	p.handedOut = append(p.handedOut, plaintext)
	return &cryptov1.DecryptResponse{Plaintext: plaintext}, nil
}

func (p *fakeProvider) Rotate(ctx context.Context, _ *cryptov1.RotateRequest, _ ...grpc.CallOption) (*cryptov1.RotateResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.enter(ctx, "Rotate"); err != nil {
		return nil, err
	}
	key := make([]byte, dataKeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	version := strconv.Itoa(len(p.keks) + 1)
	p.keks[version] = aead
	p.current = version
	return &cryptov1.RotateResponse{KekVersion: version}, nil
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newTestEnvelope(t *testing.T, provider cryptov1.KeyProviderClient, ttl time.Duration, clock *fakeClock) (*Envelope, *prometheus.Registry) {
	t.Helper()
	registry := prometheus.NewRegistry()
	envelope, err := New(provider, Config{DEKCacheTTL: ttl}, registry, WithClock(clock.Now))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return envelope, registry
}

func metricValue(t *testing.T, registry *prometheus.Registry, name string, labels map[string]string) float64 {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("Gather() error = %v", err)
	}
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.GetMetric() {
			matched := 0
			for _, pair := range metric.GetLabel() {
				if labels[pair.GetName()] == pair.GetValue() {
					matched++
				}
			}
			if matched != len(labels) {
				continue
			}
			if metric.GetCounter() != nil {
				return metric.GetCounter().GetValue()
			}
			return metric.GetGauge().GetValue()
		}
	}
	t.Fatalf("metric %s%v not found", name, labels)
	return 0
}
