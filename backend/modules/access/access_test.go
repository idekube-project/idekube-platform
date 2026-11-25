package access

import (
	"testing"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

func TestDecideRejectsInvalidCredentialsWithoutDB(t *testing.T) {
	t.Parallel()
	// Pool is nil: any database call would panic, proving invalid credentials
	// are rejected purely on HMAC verification with zero DB round-trips.
	a := &Access{
		d: &module.Deps{
			Signer: security.NewSigner("test-secret"),
		},
	}
	out, err := a.decide(t.Context(), uuid.New(), &workerv1.Authorize{
		Workspace: "ws-1",
		Ticket:    "forged",
		Session:   "also-forged",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Allowed {
		t.Fatal("expected forged credentials to be denied")
	}
}
