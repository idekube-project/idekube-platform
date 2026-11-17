package file

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	cryptov1 "github.com/idekube-project/idekube-platform/internal/gen/idekube/plugin/crypto/v1"
)

const rotationLockTestTarget = "IDEKUBE_TEST_ROTATION_LOCK_TARGET"

// AC-NFR-SEC-002: aliases and independent processes share one rotation lock without changing any key on contention.
func TestRotationLockIsSharedAcrossProcesses(t *testing.T) {
	if target := os.Getenv(rotationLockTestTarget); target != "" {
		provider := newProvider(t, target)
		_, err := provider.Rotate(t.Context(), &cryptov1.RotateRequest{})
		wantCode(t, err, codes.Aborted)
		return
	}
	dir := t.TempDir()
	original := "1:" + randomKey(t, kekSize) + "\n"
	path := writeKeyFile(t, dir, original, 0o600)
	alias := filepath.Join(dir, "current")
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	lock, err := lockRotation(path)
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRotationLockIsSharedAcrossProcesses$")
	command.Env = append(os.Environ(), rotationLockTestTarget+"="+alias)
	output, runErr := command.CombinedOutput()
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if runErr != nil {
		t.Fatalf("independent rotation bypassed the held lock: %v\n%s", runErr, output)
	}
	provider := newProvider(t, path)
	assertUnchanged(t, provider, path, original)
	if _, err := provider.Rotate(t.Context(), &cryptov1.RotateRequest{}); err != nil {
		t.Fatalf("rotation after the other process released its lock: %v", err)
	}
}

// AC-NFR-SEC-002: an unsafe rotation lock fails closed, including a FIFO that must not block the call.
func TestRotationRejectsUnsafeLockFiles(t *testing.T) {
	for _, kind := range []string{"symlink", "directory", "fifo", "permissions"} {
		t.Run(kind, func(t *testing.T) {
			original := "1:" + randomKey(t, kekSize) + "\n"
			path := writeKeyFile(t, t.TempDir(), original, 0o600)
			lockPath := path + rotationLockSuffix
			var err error
			switch kind {
			case "symlink":
				err = os.Symlink(path, lockPath)
			case "directory":
				err = os.Mkdir(lockPath, 0o700)
			case "fifo":
				err = syscall.Mkfifo(lockPath, 0o600)
			case "permissions":
				err = os.WriteFile(lockPath, nil, 0o644)
			}
			if err != nil {
				t.Fatal(err)
			}
			provider := newProvider(t, path)
			_, err = provider.Rotate(t.Context(), &cryptov1.RotateRequest{})
			wantCode(t, err, codes.FailedPrecondition)
			assertUnchanged(t, provider, path, original)
		})
	}
}

// AC-NFR-SEC-002: cancellation before rotation cannot create a new KEK.
func TestCancelledRotationDoesNotWrite(t *testing.T) {
	original := "1:" + randomKey(t, kekSize) + "\n"
	path := writeKeyFile(t, t.TempDir(), original, 0o600)
	provider := newProvider(t, path)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := provider.Rotate(ctx, &cryptov1.RotateRequest{})
	if status.Code(err) != codes.Canceled {
		t.Fatalf("canceled rotation = %v, want Canceled", err)
	}
	assertUnchanged(t, provider, path, original)
}
