package workspace

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/modules/template"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

func mustEd25519Key(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
}

func TestNormalizeAndDecodeSSHKeys(t *testing.T) {
	t.Parallel()

	k1 := mustEd25519Key(t)
	k2 := mustEd25519Key(t)

	// Empty and nil produce an empty JSON array.
	for _, in := range [][]string{nil, {}} {
		keys, raw, err := normalizeSSHKeys(in)
		if err != nil {
			t.Fatalf("normalizeSSHKeys(%v): %v", in, err)
		}
		if len(keys) != 0 || string(raw) != "[]" {
			t.Fatalf("normalizeSSHKeys(%v) = (%v, %q), want ([], \"[]\")", in, keys, string(raw))
		}
	}

	// Canonicalizes comments and deduplicates by fingerprint while preserving order.
	keys, raw, err := normalizeSSHKeys([]string{
		"  " + k1 + " user@host1  ",
		k2 + " user@host2",
		k1 + " different-comment",
	})
	if err != nil {
		t.Fatalf("normalizeSSHKeys: %v", err)
	}
	if !slices.Equal(keys, []string{k1, k2}) {
		t.Fatalf("keys = %v, want [%s %s]", keys, k1, k2)
	}
	if !slices.Equal(decodeSSHKeys(raw), keys) {
		t.Fatalf("round-trip decode mismatch")
	}

	// PostgreSQL jsonb formats arrays with spaces after commas (`["k1", "k2"]`);
	// decoded slice comparison must not produce false diffs.
	pgFormatted := json.RawMessage(`["` + k1 + `", "` + k2 + `"]`)
	if !slices.Equal(decodeSSHKeys(pgFormatted), keys) {
		t.Fatalf("decodeSSHKeys(pgFormatted) = %v, want %v", decodeSSHKeys(pgFormatted), keys)
	}

	// decodeSSHKeys handles empty, null, and corrupt JSON safely.
	for _, empty := range []json.RawMessage{nil, json.RawMessage(""), json.RawMessage("null"), json.RawMessage("[]"), json.RawMessage("{invalid")} {
		if got := decodeSSHKeys(empty); got == nil || len(got) != 0 {
			t.Fatalf("decodeSSHKeys(%q) = %#v, want empty non-nil slice", string(empty), got)
		}
	}

	// Count cap (> 50 keys).
	tooMany := make([]string, maxWorkspaceSSHKeys+1)
	for i := range tooMany {
		tooMany[i] = k1
	}
	if _, _, err := normalizeSSHKeys(tooMany); !isInvalidErr(err) {
		t.Fatalf("normalizeSSHKeys(51 keys) = %v, want 422 invalid", err)
	}

	// Single key size cap (> 16384 bytes).
	oversized := k1 + " " + strings.Repeat("a", maxWorkspaceSSHKeySize)
	if _, _, err := normalizeSSHKeys([]string{oversized}); !isInvalidErr(err) {
		t.Fatalf("normalizeSSHKeys(oversized) = %v, want 422 invalid", err)
	}

	// Rejects options, multi-line injection, and weak RSA-1024 keys.
	rsa1024, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	sshRSA1024, err := ssh.NewPublicKey(&rsa1024.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]string{
		"options":    `command="/bin/sh" ` + k1,
		"multi-line": k1 + "\n" + k2,
		"rsa-1024":   strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshRSA1024))),
		"malformed":  "ssh-ed25519 notbase64!!!",
	} {
		if _, _, err := normalizeSSHKeys([]string{bad}); !isInvalidErr(err) {
			t.Errorf("normalizeSSHKeys(%s) = %v, want 422 invalid", name, err)
		}
	}
}

func TestWorkspaceUpdateFieldsIncludesSSHKeys(t *testing.T) {
	t.Parallel()
	if got := (WorkspaceUpdate{}).fields(); slices.Contains(got, "ssh_keys") {
		t.Fatalf("omitted ssh_keys should not appear in fields(): %v", got)
	}
	empty := []string{}
	if got := (WorkspaceUpdate{SSHKeys: &empty}).fields(); !slices.Equal(got, []string{"ssh_keys"}) {
		t.Fatalf("explicit empty ssh_keys fields() = %v, want [ssh_keys]", got)
	}
}

func TestAuthorizedKeysGatingAndRevocation(t *testing.T) {
	t.Parallel()
	k1 := mustEd25519Key(t)
	k2 := mustEd25519Key(t)
	encoded, err := json.Marshal([]string{k1, k2, k1})
	if err != nil {
		t.Fatal(err)
	}
	creatorID := uuid.New()
	sshSpec := template.Spec{Endpoints: []template.Endpoint{{Name: "SSH", Path: "/ssh", Protocol: "ssh"}}}
	httpSpec := template.Spec{Endpoints: []template.Endpoint{{Name: "VS Code", Path: "/coder/", Protocol: "http"}}}

	// Nil pool proves early gates make zero DB calls.
	s := &Workspaces{}

	// Gate 1: non-SSH template never serves SSH keys.
	got, err := s.authorizedKeys(t.Context(), store.GetWorkspaceRow{
		Workspace:     store.Workspace{ID: "ws-1", CreatedBy: &creatorID, SshKeys: encoded},
		Personal:      true,
		CreatorActive: true,
	}, httpSpec)
	if err != nil || got != "" {
		t.Fatalf("non-SSH authorizedKeys = (%q, %v), want (\"\", nil)", got, err)
	}

	// Gate 2: disabled personal workspace owner revokes ALL SSH keys (including workspace ssh_keys).
	got, err = s.authorizedKeys(t.Context(), store.GetWorkspaceRow{
		Workspace:     store.Workspace{ID: "ws-1", CreatedBy: &creatorID, SshKeys: encoded},
		Personal:      true,
		CreatorActive: false,
	}, sshSpec)
	if err != nil || got != "" {
		t.Fatalf("disabled personal authorizedKeys = (%q, %v), want (\"\", nil)", got, err)
	}

	// Shared team workspace with inactive/deleted creator still serves workspace-level ssh_keys (deduplicated).
	got, err = s.authorizedKeys(t.Context(), store.GetWorkspaceRow{
		Workspace:     store.Workspace{ID: "ws-2", CreatedBy: &creatorID, SshKeys: encoded},
		Personal:      false,
		CreatorActive: false,
	}, sshSpec)
	if err != nil {
		t.Fatalf("shared inactive-creator authorizedKeys error: %v", err)
	}
	want := k1 + "\n" + k2 + "\n"
	if got != want {
		t.Fatalf("shared authorizedKeys = %q, want %q", got, want)
	}
}

func isInvalidErr(err error) bool {
	var apiErr *apierr.Error
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusUnprocessableEntity && apiErr.Code == "invalid"
}
