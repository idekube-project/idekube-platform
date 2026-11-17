package file

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	jsonvalidator "github.com/santhosh-tekuri/jsonschema/v6"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	cryptov1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/crypto/v1"
)

func configFor(t *testing.T, path string) json.RawMessage {
	t.Helper()
	config, err := json.Marshal(Config{KeyFile: path})
	if err != nil {
		t.Fatal(err)
	}
	return config
}

func newProvider(t *testing.T, path string) *Provider {
	t.Helper()
	server, err := New(context.Background(), configFor(t, path))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return server.(*Provider)
}

func describe(t *testing.T, p *Provider) *cryptov1.KeyProviderDescriptor {
	t.Helper()
	descriptor, err := p.Describe(context.Background(), &emptypb.Empty{})
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	return descriptor
}

func generate(t *testing.T, p *Provider) *cryptov1.DataKey {
	t.Helper()
	dataKey, err := p.GenerateDataKey(context.Background(), &cryptov1.GenerateDataKeyRequest{})
	if err != nil {
		t.Fatalf("GenerateDataKey() error = %v", err)
	}
	return dataKey
}

func mustDecrypt(t *testing.T, p *Provider, dataKey *cryptov1.DataKey) {
	t.Helper()
	response, err := p.Decrypt(context.Background(), &cryptov1.DecryptRequest{Ciphertext: dataKey.GetCiphertext(), KekVersion: dataKey.GetKekVersion()})
	if err != nil {
		t.Fatalf("Decrypt(version %s) error = %v", dataKey.GetKekVersion(), err)
	}
	if !bytes.Equal(response.GetPlaintext(), dataKey.GetPlaintext()) {
		t.Fatal("Decrypt() returned a different data key")
	}
}

func wantCode(t *testing.T, err error, code codes.Code) {
	t.Helper()
	if status.Code(err) != code {
		t.Fatalf("error = %v, want code %s", err, code)
	}
}

func TestNewValidatesConfig(t *testing.T) {
	path := writeKeyFile(t, t.TempDir(), "1:"+randomKey(t, kekSize)+"\n", 0o600)
	if _, err := New(context.Background(), configFor(t, path)); err != nil {
		t.Fatalf("New() with a valid config error = %v", err)
	}
	for name, config := range map[string]string{
		"empty":         "",
		"null":          "null",
		"no keyFile":    "{}",
		"relative path": `{"keyFile":"keys"}`,
		"unknown field": `{"keyFile":"` + path + `","kek":"inline"}`,
		"trailing data": `{"keyFile":"` + path + `"} {}`,
		"missing file":  `{"keyFile":"/nonexistent/idekube/keys"}`,
	} {
		if _, err := New(context.Background(), json.RawMessage(config)); err == nil {
			t.Fatalf("%s: New() accepted %q", name, config)
		}
	}
}

func TestConfigSchemaAgreesWithNew(t *testing.T) {
	doc, err := jsonvalidator.UnmarshalJSON(bytes.NewReader(ConfigSchema()))
	if err != nil {
		t.Fatalf("decode schema: %v", err)
	}
	compiler := jsonvalidator.NewCompiler()
	if err := compiler.AddResource("mem:///file.schema.json", doc); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("mem:///file.schema.json")
	if err != nil {
		t.Fatalf("compile schema: %v", err)
	}
	for config, valid := range map[string]bool{
		`{"keyFile":"/etc/idekube/kek/keys"}`: true,
		`{}`:                                  false,
		`{"keyFile":"keys"}`:                  false,
		`{"keyFile":"/etc/idekube/kek/keys","extra":true}`: false,
	} {
		value, err := jsonvalidator.UnmarshalJSON(strings.NewReader(config))
		if err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(value); (err == nil) != valid {
			t.Fatalf("schema validation of %s = %v, want valid=%v", config, err, valid)
		}
		if !valid {
			if _, err := parseConfig(json.RawMessage(config)); err == nil {
				t.Fatalf("parseConfig() accepted %s that the schema rejects", config)
			}
		}
	}
}

func TestDescribeListsVersions(t *testing.T) {
	path := writeKeyFile(t, t.TempDir(), "2:"+randomKey(t, kekSize)+"\n10:"+randomKey(t, kekSize)+"\n1:"+randomKey(t, kekSize)+"\n", 0o600)
	descriptor := describe(t, newProvider(t, path))
	if descriptor.GetName() != Name || descriptor.GetCurrentKekVersion() != "10" || !slices.Equal(descriptor.GetKekVersions(), []string{"1", "2", "10"}) {
		t.Fatalf("Describe() = %v, want name file, current 10, versions [1 2 10]", descriptor)
	}
}

func TestGenerateDataKeyRoundTrip(t *testing.T) {
	provider := newProvider(t, writeKeyFile(t, t.TempDir(), "1:"+randomKey(t, kekSize)+"\n2:"+randomKey(t, kekSize)+"\n", 0o600))
	first, second := generate(t, provider), generate(t, provider)
	for _, dataKey := range []*cryptov1.DataKey{first, second} {
		if len(dataKey.GetPlaintext()) != kekSize || dataKey.GetKekVersion() != "2" {
			t.Fatalf("data key of %d bytes under version %s, want %d bytes under the highest version 2", len(dataKey.GetPlaintext()), dataKey.GetKekVersion(), kekSize)
		}
		if bytes.Contains(dataKey.GetCiphertext(), dataKey.GetPlaintext()) {
			t.Fatal("wrapped data key contains the plaintext data key")
		}
		mustDecrypt(t, provider, dataKey)
	}
	if bytes.Equal(first.GetPlaintext(), second.GetPlaintext()) || bytes.Equal(first.GetCiphertext(), second.GetCiphertext()) {
		t.Fatal("two GenerateDataKey calls returned the same key")
	}
}

func TestDecryptRejectsInvalidRequests(t *testing.T) {
	provider := newProvider(t, writeKeyFile(t, t.TempDir(), "1:"+randomKey(t, kekSize)+"\n2:"+randomKey(t, kekSize)+"\n", 0o600))
	dataKey := generate(t, provider)
	tampered := bytes.Clone(dataKey.GetCiphertext())
	tampered[len(tampered)-1] ^= 0x01
	for name, test := range map[string]struct {
		request *cryptov1.DecryptRequest
		code    codes.Code
	}{
		"unknown version":     {&cryptov1.DecryptRequest{Ciphertext: dataKey.GetCiphertext(), KekVersion: "3"}, codes.NotFound},
		"version not numeric": {&cryptov1.DecryptRequest{Ciphertext: dataKey.GetCiphertext(), KekVersion: "v2"}, codes.InvalidArgument},
		"relabelled version":  {&cryptov1.DecryptRequest{Ciphertext: dataKey.GetCiphertext(), KekVersion: "1"}, codes.InvalidArgument},
		"tampered":            {&cryptov1.DecryptRequest{Ciphertext: tampered, KekVersion: "2"}, codes.InvalidArgument},
		"truncated":           {&cryptov1.DecryptRequest{Ciphertext: dataKey.GetCiphertext()[1:], KekVersion: "2"}, codes.InvalidArgument},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := provider.Decrypt(context.Background(), test.request)
			wantCode(t, err, test.code)
		})
	}
}

func TestRotateAppendsVersionToWritableFile(t *testing.T) {
	original := "# production KEKs\n1:" + randomKey(t, kekSize)
	path := writeKeyFile(t, t.TempDir(), original, 0o600)
	provider := newProvider(t, path)
	before := generate(t, provider)

	response, err := provider.Rotate(context.Background(), &cryptov1.RotateRequest{})
	if err != nil {
		t.Fatalf("Rotate() error = %v", err)
	}
	if response.GetKekVersion() != "2" {
		t.Fatalf("Rotate() = version %s, want 2", response.GetKekVersion())
	}
	after := generate(t, provider)
	if after.GetKekVersion() != "2" {
		t.Fatalf("GenerateDataKey() after rotation uses version %s, want 2", after.GetKekVersion())
	}
	mustDecrypt(t, provider, before)
	mustDecrypt(t, provider, after)

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(content), original+"\n2:") {
		t.Fatal("rotation did not keep the existing lines and append version 2")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("rotated key file permissions = %#o, want 0600", info.Mode().Perm())
	}
	restarted := newProvider(t, path)
	mustDecrypt(t, restarted, before)
	mustDecrypt(t, restarted, after)
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("key file directory holds %d entries after rotation, want the key file and its rotation lock", len(entries))
	}
	lock, err := os.Stat(path + rotationLockSuffix)
	if err != nil || !lock.Mode().IsRegular() || lock.Mode().Perm() != rotatedPerm {
		t.Fatalf("rotation lock = %v, %v, want a regular file with permissions 0600", lock, err)
	}
}

func TestRotateRefusesReadOnlyKeyFile(t *testing.T) {
	original := "1:" + randomKey(t, kekSize) + "\n"
	path := writeKeyFile(t, t.TempDir(), original, 0o400)
	provider := newProvider(t, path)
	_, err := provider.Rotate(context.Background(), &cryptov1.RotateRequest{})
	wantCode(t, err, codes.FailedPrecondition)
	if !strings.Contains(err.Error(), "adding a line") {
		t.Fatalf("Rotate() error %q does not explain how to rotate the file provider", err)
	}
	assertUnchanged(t, provider, path, original)
}

func TestRotateRefusesReadOnlyDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	original := "1:" + randomKey(t, kekSize) + "\n"
	dir := t.TempDir()
	path := writeKeyFile(t, dir, original, 0o600)
	provider := newProvider(t, path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	_, err := provider.Rotate(context.Background(), &cryptov1.RotateRequest{})
	wantCode(t, err, codes.FailedPrecondition)
	assertUnchanged(t, provider, path, original)
}

func assertUnchanged(t *testing.T, provider *Provider, path, original string) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != original {
		t.Fatal("a refused rotation changed the key file")
	}
	if descriptor := describe(t, provider); descriptor.GetCurrentKekVersion() != "1" {
		t.Fatalf("a refused rotation changed the current version to %s", descriptor.GetCurrentKekVersion())
	}
}

func TestRotateWritesThroughSymlink(t *testing.T) {
	dir := t.TempDir()
	target := writeKeyFile(t, dir, "1:"+randomKey(t, kekSize)+"\n", 0o600)
	link := filepath.Join(dir, "current")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	provider := newProvider(t, link)
	if _, err := provider.Rotate(context.Background(), &cryptov1.RotateRequest{}); err != nil {
		t.Fatalf("Rotate() error = %v", err)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("rotation replaced the symlink instead of its target")
	}
	if descriptor := describe(t, newProvider(t, target)); descriptor.GetCurrentKekVersion() != "2" {
		t.Fatalf("symlink target current version = %s, want 2", descriptor.GetCurrentKekVersion())
	}
}

func TestDecryptPicksUpVersionAddedElsewhere(t *testing.T) {
	path := writeKeyFile(t, t.TempDir(), "1:"+randomKey(t, kekSize)+"\n", 0o600)
	stale, rotating := newProvider(t, path), newProvider(t, path)
	if _, err := rotating.Rotate(context.Background(), &cryptov1.RotateRequest{}); err != nil {
		t.Fatal(err)
	}
	mustDecrypt(t, stale, generate(t, rotating))
	if descriptor := describe(t, stale); descriptor.GetCurrentKekVersion() != "2" {
		t.Fatalf("current version after reload = %s, want 2", descriptor.GetCurrentKekVersion())
	}
}

func TestConcurrentRotateAndUse(t *testing.T) {
	provider := newProvider(t, writeKeyFile(t, t.TempDir(), "1:"+randomKey(t, kekSize)+"\n", 0o600))
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := provider.Rotate(context.Background(), &cryptov1.RotateRequest{}); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			dataKey, err := provider.GenerateDataKey(context.Background(), &cryptov1.GenerateDataKeyRequest{})
			if err != nil {
				t.Error(err)
				return
			}
			if _, err := provider.Decrypt(context.Background(), &cryptov1.DecryptRequest{Ciphertext: dataKey.GetCiphertext(), KekVersion: dataKey.GetKekVersion()}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if descriptor := describe(t, provider); descriptor.GetCurrentKekVersion() != "5" || len(descriptor.GetKekVersions()) != 5 {
		t.Fatalf("after 4 concurrent rotations Describe() = %v, want versions 1..5", descriptor)
	}
}
