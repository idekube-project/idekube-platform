package file_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/idekube-project/idekube-platform/internal/core/crypto"
	cryptov1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/crypto/v1"
	"github.com/idekube-project/idekube-platform/plugins/crypto/file"
)

// localClient calls the provider in process, standing in for the plugin framework's generated local binding.
type localClient struct {
	server cryptov1.KeyProviderServer
}

func (c localClient) Describe(ctx context.Context, in *emptypb.Empty, _ ...grpc.CallOption) (*cryptov1.KeyProviderDescriptor, error) {
	return c.server.Describe(ctx, in)
}

func (c localClient) GenerateDataKey(ctx context.Context, in *cryptov1.GenerateDataKeyRequest, _ ...grpc.CallOption) (*cryptov1.DataKey, error) {
	return c.server.GenerateDataKey(ctx, in)
}

func (c localClient) Decrypt(ctx context.Context, in *cryptov1.DecryptRequest, _ ...grpc.CallOption) (*cryptov1.DecryptResponse, error) {
	return c.server.Decrypt(ctx, in)
}

func (c localClient) Rotate(ctx context.Context, in *cryptov1.RotateRequest, _ ...grpc.CallOption) (*cryptov1.RotateResponse, error) {
	return c.server.Rotate(ctx, in)
}

func start(t *testing.T, keyFile string) (*crypto.Envelope, cryptov1.KeyProviderClient) {
	t.Helper()
	config, err := json.Marshal(file.Config{KeyFile: keyFile})
	if err != nil {
		t.Fatal(err)
	}
	server, err := file.New(context.Background(), config)
	if err != nil {
		t.Fatalf("file.New() error = %v", err)
	}
	client := localClient{server: server}
	envelope, err := crypto.New(client, crypto.Config{DEKCacheTTL: time.Hour}, prometheus.NewRegistry())
	if err != nil {
		t.Fatalf("crypto.New() error = %v", err)
	}
	if err := envelope.LoadKeys(context.Background()); err != nil {
		t.Fatalf("LoadKeys() error = %v", err)
	}
	return envelope, client
}

// AC-NFR-SEC-002: with the builtin file provider, values sealed before a KEK rotation stay readable after it and after a restart.
func TestEnvelopeWithFileProviderSurvivesRotationAndRestart(t *testing.T) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "keys")
	if err := os.WriteFile(keyFile, []byte("1:"+base64.StdEncoding.EncodeToString(key)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	envelope, client := start(t, keyFile)
	owner := crypto.AssociatedData("scm_tokens", "access_token", "01jbx5d5a0000000000000000a")
	before, err := envelope.Seal(context.Background(), []byte("sealed under version 1"), owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Rotate(context.Background(), &cryptov1.RotateRequest{}); err != nil {
		t.Fatalf("Rotate() error = %v", err)
	}
	after, err := envelope.Seal(context.Background(), []byte("sealed under version 2"), owner)
	if err != nil {
		t.Fatal(err)
	}

	restarted, _ := start(t, keyFile)
	for _, value := range []struct {
		sealed []byte
		want   string
	}{{before, "sealed under version 1"}, {after, "sealed under version 2"}} {
		got, err := restarted.Open(context.Background(), value.sealed, owner)
		if err != nil {
			t.Fatalf("Open() after rotation and restart error = %v", err)
		}
		if !bytes.Equal(got, []byte(value.want)) {
			t.Fatalf("Open() = %q, want %q", got, value.want)
		}
	}
}
