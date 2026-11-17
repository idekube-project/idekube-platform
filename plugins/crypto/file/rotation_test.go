package file

import (
	"context"
	"sync"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	cryptov1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/crypto/v1"
)

// AC-NFR-SEC-002: every KEK acknowledged by a concurrent provider must survive a process restart.
func TestConcurrentProviderRotationsPreserveEveryKey(t *testing.T) {
	const providers = 8
	path := writeKeyFile(t, t.TempDir(), "1:"+randomKey(t, kekSize)+"\n", 0o600)
	instances := make([]*Provider, providers)
	for i := range instances {
		instances[i] = newProvider(t, path)
	}
	start := make(chan struct{})
	keys := make(chan *cryptov1.DataKey, providers)
	var group sync.WaitGroup
	for _, instance := range instances {
		group.Go(func() {
			<-start
			if _, err := instance.Rotate(context.Background(), &cryptov1.RotateRequest{}); err != nil {
				if status.Code(err) != codes.Aborted {
					t.Error(err)
				}
				return
			}
			key, err := instance.GenerateDataKey(context.Background(), &cryptov1.GenerateDataKeyRequest{})
			if err != nil {
				t.Error(err)
				return
			}
			keys <- key
		})
	}
	close(start)
	group.Wait()
	close(keys)
	loaded := newProvider(t, path)
	versions := map[string]bool{}
	for key := range keys {
		if versions[key.GetKekVersion()] {
			t.Errorf("concurrent rotations acknowledged the same KEK version %s", key.GetKekVersion())
		}
		versions[key.GetKekVersion()] = true
		if _, err := loaded.Decrypt(context.Background(), &cryptov1.DecryptRequest{Ciphertext: key.GetCiphertext(), KekVersion: key.GetKekVersion()}); err != nil {
			t.Errorf("acknowledged KEK version %s was lost after restart: %v", key.GetKekVersion(), err)
		}
	}
	if len(versions) == 0 {
		t.Fatal("no concurrent rotation succeeded")
	}
	if descriptor := describe(t, loaded); len(descriptor.GetKekVersions()) != len(versions)+1 {
		t.Errorf("concurrent rotations left %d KEKs, want %d", len(descriptor.GetKekVersions()), len(versions)+1)
	}
}
