package user

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

func TestAvatarURLUsesPlatformCDN(t *testing.T) {
	id := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	if got := AvatarURL(nil, store.User{ID: id, AvatarVersion: 0}); got != nil {
		t.Fatalf("expected nil for version 0, got %q", *got)
	}

	without := AvatarURL(nil, store.User{ID: id, AvatarVersion: 3})
	if without == nil || *without != "/v1/users/11111111-1111-1111-1111-111111111111/avatar?v=3" {
		t.Fatalf("AvatarURL without CDN = %v", without)
	}

	cdnStore := settings.NewStore(nil, "")
	if err := cdnStore.Register(settings.New("platform", "Platform", func() platform.Settings {
		return platform.Settings{CDNURL: "https://cdn.example.com/"}
	})); err != nil {
		t.Fatal(err)
	}
	with := AvatarURL(cdnStore, store.User{ID: id, AvatarVersion: 3})
	if with == nil || *with != "https://cdn.example.com/v1/users/11111111-1111-1111-1111-111111111111/avatar?v=3" {
		t.Fatalf("AvatarURL with CDN = %v", with)
	}
}

func TestAvatarCDNOriginResponseAndHTTP304(t *testing.T) {
	id := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	payload := []byte("fake-png-avatar")
	sum := sha256.Sum256(payload)
	wantETag := `"` + hex.EncodeToString(sum[:]) + `"`

	a := api.New(nil, settings.NewStore(nil, ""), &apierr.Errors{}, "1")
	api.Register(a, api.Operation(http.MethodGet, "/v1/users/{user_id}/avatar", "get_avatar", "account"), api.Public,
		func(_ context.Context, _ *api.Request, in *avatarGetIn) (*platform.PublicAsset, error) {
			return buildAvatarResponse(payload, 2, in.Version, in.IfNoneMatch), nil
		})
	srv := httptest.NewServer(a.Mux)
	defer srv.Close()

	doGet := func(path, ifNoneMatch string) (int, http.Header, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, resp.Header, body
	}

	base := "/v1/users/" + id.String() + "/avatar"
	st, hdr, body := doGet(base+"?v=2", "")
	if st != http.StatusOK {
		t.Fatalf("status = %d, want 200", st)
	}
	if hdr.Get("Content-Type") != "image/png" {
		t.Fatalf("Content-Type = %q", hdr.Get("Content-Type"))
	}
	if hdr.Get("ETag") != wantETag {
		t.Fatalf("ETag = %q, want %q", hdr.Get("ETag"), wantETag)
	}
	if hdr.Get("Cache-Control") != platform.ImmutableCacheControl {
		t.Fatalf("Cache-Control = %q", hdr.Get("Cache-Control"))
	}
	if hdr.Get("Access-Control-Allow-Origin") != "*" || hdr.Get("Cross-Origin-Resource-Policy") != "cross-origin" || hdr.Get("Vary") != "Origin" {
		t.Fatalf("unexpected CORS/CORP headers: %v", hdr)
	}
	if hdr.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", hdr.Get("X-Content-Type-Options"))
	}
	if !bytes.Equal(body, payload) {
		t.Fatalf("body mismatch: %q", body)
	}

	for _, path := range []string{base, base + "?v=1", base + "?v=abc"} {
		_, h, _ := doGet(path, "")
		if h.Get("Cache-Control") != platform.RevalidateCacheControl {
			t.Fatalf("%s Cache-Control = %q, want %q", path, h.Get("Cache-Control"), platform.RevalidateCacheControl)
		}
	}

	st, h, b := doGet(base+"?v=2", wantETag)
	if st != http.StatusNotModified || len(b) != 0 || h.Get("ETag") != wantETag {
		t.Fatalf("304 check failed: status=%d len=%d etag=%q", st, len(b), h.Get("ETag"))
	}
}
