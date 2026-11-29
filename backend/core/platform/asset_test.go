package platform_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

func TestPublicAssetAndHTTP304(t *testing.T) {
	digest := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	payload := []byte("png-bytes")

	type assetIn struct {
		Version     string `query:"v"`
		IfNoneMatch string `header:"If-None-Match"`
	}

	a := api.New(nil, settings.NewStore(nil, ""), &apierr.Errors{}, "1")
	api.Register(a, api.Operation(http.MethodGet, "/v1/test-asset", "get_test_asset", "test"), api.Public,
		func(_ context.Context, _ *api.Request, in *assetIn) (*platform.PublicAsset, error) {
			asset := platform.NewPublicAsset("image/png", payload, digest, in.Version == "1", in.IfNoneMatch)
			return &asset, nil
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

	status, hdr, body := doGet("/v1/test-asset?v=1", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if hdr.Get("Content-Type") != "image/png" {
		t.Fatalf("Content-Type = %q", hdr.Get("Content-Type"))
	}
	if hdr.Get("ETag") != `"`+digest+`"` {
		t.Fatalf("ETag = %q", hdr.Get("ETag"))
	}
	if hdr.Get("Cache-Control") != platform.ImmutableCacheControl {
		t.Fatalf("Cache-Control = %q", hdr.Get("Cache-Control"))
	}
	if hdr.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("ACAO = %q", hdr.Get("Access-Control-Allow-Origin"))
	}
	if hdr.Get("Cross-Origin-Resource-Policy") != "cross-origin" {
		t.Fatalf("CORP = %q", hdr.Get("Cross-Origin-Resource-Policy"))
	}
	if hdr.Get("Vary") != "Origin" {
		t.Fatalf("Vary = %q", hdr.Get("Vary"))
	}
	if hdr.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", hdr.Get("X-Content-Type-Options"))
	}
	if !bytes.Equal(body, payload) {
		t.Fatalf("body = %q, want %q", body, payload)
	}

	for _, path := range []string{"/v1/test-asset", "/v1/test-asset?v=2"} {
		_, h, _ := doGet(path, "")
		if h.Get("Cache-Control") != platform.RevalidateCacheControl {
			t.Fatalf("%s Cache-Control = %q, want %q", path, h.Get("Cache-Control"), platform.RevalidateCacheControl)
		}
	}

	for _, inm := range []string{`"` + digest + `"`, `W/"` + digest + `"`, `"other", W/"` + digest + `"`, `*`} {
		st, h, b := doGet("/v1/test-asset?v=1", inm)
		if st != http.StatusNotModified {
			t.Fatalf("If-None-Match=%s: status = %d, want 304", inm, st)
		}
		if len(b) != 0 {
			t.Fatalf("If-None-Match=%s: expected empty body, got %d bytes", inm, len(b))
		}
		if h.Get("ETag") != `"`+digest+`"` {
			t.Fatalf("304 ETag = %q", h.Get("ETag"))
		}
		if h.Get("Cache-Control") != platform.ImmutableCacheControl {
			t.Fatalf("304 Cache-Control = %q", h.Get("Cache-Control"))
		}
	}

	st, _, _ := doGet("/v1/test-asset", `"different"`)
	if st != http.StatusOK {
		t.Fatalf("non-matching If-None-Match status = %d, want 200", st)
	}
}
