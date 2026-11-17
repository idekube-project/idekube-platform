package file

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sync"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	cryptov1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/crypto/v1"
)

const (
	Name = "file"

	nonceSize  = 12
	wrappedLen = nonceSize + kekSize + 16

	rotateHint = "the key file is not writable: rotate the file KeyProvider by adding a line <version>:<base64 32-byte key> " +
		"with a higher version to the key file (for example in its Kubernetes Secret) and rolling the processes that use it"
)

//go:embed schema.json
var configSchema []byte

// ConfigSchema returns the JSON Schema of the provider's configuration.
func ConfigSchema() []byte {
	return bytes.Clone(configSchema)
}

type Config struct {
	KeyFile string `json:"keyFile"`
}

// Provider keeps versioned KEKs from a local key file. The highest version wraps new data keys; every version unwraps.
type Provider struct {
	cryptov1.UnimplementedKeyProviderServer
	keyFile string

	mu   sync.Mutex
	keys keySet
}

var _ cryptov1.KeyProviderServer = (*Provider)(nil)

func New(_ context.Context, config json.RawMessage) (cryptov1.KeyProviderServer, error) {
	parsed, err := parseConfig(config)
	if err != nil {
		return nil, err
	}
	keys, err := loadKeyFile(parsed.KeyFile)
	if err != nil {
		return nil, err
	}
	return &Provider{keyFile: parsed.KeyFile, keys: keys}, nil
}

func parseConfig(config json.RawMessage) (Config, error) {
	decoder := json.NewDecoder(bytes.NewReader(config))
	decoder.DisallowUnknownFields()
	var parsed Config
	if err := decoder.Decode(&parsed); err != nil {
		return Config{}, fmt.Errorf("file key provider: decode config: %w", err)
	}
	if decoder.More() {
		return Config{}, errors.New("file key provider: config has trailing data")
	}
	if !filepath.IsAbs(parsed.KeyFile) {
		return Config{}, fmt.Errorf("file key provider: config keyFile %q must be an absolute path", parsed.KeyFile)
	}
	return parsed, nil
}

func (p *Provider) Describe(context.Context, *emptypb.Empty) (*cryptov1.KeyProviderDescriptor, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	descriptor := &cryptov1.KeyProviderDescriptor{Name: Name, CurrentKekVersion: formatVersion(p.keys.current())}
	for _, version := range p.keys.versions {
		descriptor.KekVersions = append(descriptor.KekVersions, formatVersion(version))
	}
	return descriptor, nil
}

func (p *Provider) GenerateDataKey(context.Context, *cryptov1.GenerateDataKeyRequest) (*cryptov1.DataKey, error) {
	p.mu.Lock()
	version := p.keys.current()
	kek := p.keys.keks[version]
	p.mu.Unlock()
	plaintext := make([]byte, kekSize)
	nonce := make([]byte, nonceSize, wrappedLen)
	if _, err := rand.Read(plaintext); err != nil {
		return nil, status.Errorf(codes.Internal, "file key provider: generate data key: %v", err)
	}
	if _, err := rand.Read(nonce); err != nil {
		clear(plaintext)
		return nil, status.Errorf(codes.Internal, "file key provider: generate nonce: %v", err)
	}
	versionText := formatVersion(version)
	wrapped := kek.Seal(nonce, nonce, plaintext, wrapAssociatedData(versionText))
	return &cryptov1.DataKey{Plaintext: plaintext, Ciphertext: wrapped, KekVersion: versionText}, nil
}

func (p *Provider) Decrypt(_ context.Context, request *cryptov1.DecryptRequest) (*cryptov1.DecryptResponse, error) {
	version, err := parseVersion(request.GetKekVersion())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "file key provider: %v", err)
	}
	kek, err := p.kek(version)
	if err != nil {
		return nil, err
	}
	wrapped := request.GetCiphertext()
	if len(wrapped) != wrappedLen {
		return nil, status.Errorf(codes.InvalidArgument, "file key provider: wrapped data key is %d bytes, want %d", len(wrapped), wrappedLen)
	}
	plaintext, err := kek.Open(nil, wrapped[:nonceSize], wrapped[nonceSize:], wrapAssociatedData(request.GetKekVersion()))
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "file key provider: wrapped data key failed authentication")
	}
	return &cryptov1.DecryptResponse{Plaintext: plaintext}, nil
}

// kek reloads the key file once for an unknown version, so a version added by a rotation elsewhere (another replica,
// or an operator editing the file) becomes usable without a restart.
func (p *Provider) kek(version uint64) (cipher.AEAD, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if aead, ok := p.keys.keks[version]; ok {
		return aead, nil
	}
	keys, err := loadKeyFile(p.keyFile)
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "%v", err)
	}
	p.keys = keys
	aead, ok := keys.keks[version]
	if !ok {
		return nil, status.Errorf(codes.NotFound, "file key provider: KEK version %d is not in the key file", version)
	}
	return aead, nil
}

// Rotate starts from the file on disk rather than memory, so lines added to the file since startup are kept.
func (p *Provider) Rotate(ctx context.Context, _ *cryptov1.RotateRequest) (_ *cryptov1.RotateResponse, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	target, err := filepath.EvalSymlinks(p.keyFile)
	if err != nil {
		return nil, status.Errorf(codes.FailedPrecondition, "file key provider: resolve key file: %v", err)
	}
	lock, err := lockRotation(target)
	if err != nil {
		return nil, err
	}
	// The lock file survives rename and stays present so every process locks the same inode.
	defer func() {
		if closeErr := lock.Close(); closeErr != nil {
			err = errors.Join(err, status.Errorf(codes.Internal, "file key provider: close rotation lock: %v", closeErr))
		}
	}()
	current, err := readKeyFile(target)
	if err != nil {
		return nil, status.Errorf(codes.FailedPrecondition, "%v", err)
	}
	defer clear(current)
	keys, err := parseKeyFile(target, current)
	if err != nil {
		return nil, status.Errorf(codes.FailedPrecondition, "%v", err)
	}
	if keys.current() == math.MaxUint64 {
		return nil, status.Error(codes.FailedPrecondition, "file key provider: the key file already holds the highest possible version")
	}
	version := keys.current() + 1
	key := make([]byte, kekSize)
	defer clear(key)
	if _, err := rand.Read(key); err != nil {
		return nil, status.Errorf(codes.Internal, "file key provider: generate KEK: %v", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	if err := appendKey(target, current, version, key); err != nil {
		if errors.Is(err, errReadOnly) {
			return nil, status.Error(codes.FailedPrecondition, "file key provider: "+rotateHint)
		}
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	if err := keys.add(version, key); err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	p.keys = keys
	return &cryptov1.RotateResponse{KekVersion: formatVersion(version)}, nil
}

// wrapAssociatedData binds a wrapped data key to its KEK version, so it cannot be relabelled as another version.
func wrapAssociatedData(version string) []byte {
	return []byte("idekube.plugin.crypto.v1.file/" + version)
}
