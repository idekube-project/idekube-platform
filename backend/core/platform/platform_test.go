package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

func TestSettingsCDNURL(t *testing.T) {
	// NormalizeDoc trims whitespace and trailing slashes without mutating input.
	rawDoc := settings.Doc{"cdn_url": "  https://cdn.example.com/assets///  "}
	doc := Settings{}.NormalizeDoc(rawDoc)
	if doc["cdn_url"] != "https://cdn.example.com/assets" {
		t.Fatalf("normalized cdn_url = %q", doc["cdn_url"])
	}
	if rawDoc["cdn_url"] != "  https://cdn.example.com/assets///  " {
		t.Fatalf("NormalizeDoc mutated input doc: %v", rawDoc)
	}

	// Already-clean or absent cdn_url passes through cleanly.
	cleanDoc := settings.Doc{"cdn_url": "https://cdn.example.com"}
	if got := (Settings{}).NormalizeDoc(cleanDoc); got["cdn_url"] != "https://cdn.example.com" {
		t.Fatalf("clean doc changed: %v", got)
	}
	if got := (Settings{}).NormalizeDoc(settings.Doc{"site_name": "IDEKube"}); got["site_name"] != "IDEKube" {
		t.Fatalf("unrelated doc changed: %v", got)
	}

	valid := []string{
		"",
		"https://cdn.example.com",
		"http://cdn.local:8080",
		"https://cdn.example.com/prefix",
		"https://[::1]:8443",
	}
	for _, u := range valid {
		if err := (Settings{CDNURL: u}).Validate(); err != nil {
			t.Errorf("Validate(%q) unexpected error: %v", u, err)
		}
	}

	invalid := []string{
		"ftp://cdn.example.com",
		"javascript:alert(1)",
		"cdn.example.com",
		"https://",
		"https://user:pass@cdn.example.com",
		"https://cdn.example.com?foo=bar",
		"https://cdn.example.com?",
		"https://cdn.example.com#section",
		"https://cdn.example.com#",
		"https://cdn.example.com/has space",
		"https://cdn.example.com/\tbad",
		"https://cdn.example.com/\nbad",
		`https://cdn.example.com/a"b`,
		`https://cdn.example.com/a'b`,
		`https://cdn.example.com/a\b`,
		"https://cdn.example.com/a)b",
		"https://cdn.example.com/a(b",
		"https://cdn.example.com/a<b>c",
	}
	for _, u := range invalid {
		if err := (Settings{CDNURL: u}).Validate(); err == nil {
			t.Errorf("Validate(%q) expected error", u)
		}
	}

	// Settings store decodes through NormalizeDoc + Validate.
	st := settings.NewStore(nil, "")
	if err := st.Register(Section); err != nil {
		t.Fatal(err)
	}
	overlaid, err := Section.Overlay(st, settings.Doc{"cdn_url": "  https://cdn.example.com/static/  "})
	if err != nil {
		t.Fatalf("Overlay valid cdn_url failed: %v", err)
	}
	if overlaid.CDNURL != "https://cdn.example.com/static" {
		t.Fatalf("overlaid CDNURL = %q", overlaid.CDNURL)
	}
	if _, err := Section.Overlay(st, settings.Doc{"cdn_url": "ftp://cdn.example.com"}); err == nil {
		t.Fatal("Overlay expected validation error for ftp://")
	}
	for _, bad := range []string{"https://cdn.example.com?", "https://cdn.example.com?/", "https://cdn.example.com#"} {
		if _, err := Section.Overlay(st, settings.Doc{"cdn_url": bad}); err == nil {
			t.Errorf("Overlay(%q) expected validation error", bad)
		}
	}
}

func TestCDNURLAndAssetURL(t *testing.T) {
	if got := CDNURL(nil); got != "" {
		t.Fatalf("CDNURL(nil) = %q", got)
	}
	if got := AssetURL(nil, "/v1/branding/images/logo?v=1"); got != "/v1/branding/images/logo?v=1" {
		t.Fatalf("AssetURL(nil) = %q", got)
	}

	emptyStore := settings.NewStore(nil, "")
	if err := emptyStore.Register(Section); err != nil {
		t.Fatal(err)
	}
	if got := CDNURL(emptyStore); got != "" {
		t.Fatalf("CDNURL(emptyStore) = %q", got)
	}
	if got := AssetURL(emptyStore, "/v1/users/123/avatar?v=1"); got != "/v1/users/123/avatar?v=1" {
		t.Fatalf("AssetURL(emptyStore) = %q", got)
	}

	cdnStore := settings.NewStore(nil, "")
	if err := cdnStore.Register(settings.New("platform", "Platform", func() Settings {
		return Settings{CDNURL: "  https://cdn.example.com/assets///  "}
	})); err != nil {
		t.Fatal(err)
	}
	if got := CDNURL(cdnStore); got != "https://cdn.example.com/assets" {
		t.Fatalf("CDNURL(cdnStore) = %q", got)
	}
	if got := AssetURL(cdnStore, "/v1/branding/images/logo?v=abc"); got != "https://cdn.example.com/assets/v1/branding/images/logo?v=abc" {
		t.Fatalf("AssetURL(cdnStore, leading slash) = %q", got)
	}
	if got := AssetURL(cdnStore, "v1/users/123/avatar?v=2"); got != "https://cdn.example.com/assets/v1/users/123/avatar?v=2" {
		t.Fatalf("AssetURL(cdnStore, no leading slash) = %q", got)
	}
	if got := AssetURL(cdnStore, ""); got != "" {
		t.Fatalf("AssetURL(cdnStore, empty) = %q", got)
	}
}

func TestPublicAssetAndHTTP304(t *testing.T) {
	digest := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	payload := []byte("png-bytes")

	type assetIn struct {
		Version     string `query:"v"`
		IfNoneMatch string `header:"If-None-Match"`
	}

	a := api.New(nil, settings.NewStore(nil, ""), &apierr.Errors{}, "1")
	api.Register(a, api.Operation(http.MethodGet, "/v1/test-asset", "get_test_asset", "test"), api.Public,
		func(_ context.Context, _ *api.Request, in *assetIn) (*PublicAsset, error) {
			asset := NewPublicAsset("image/png", payload, digest, in.Version == "1", in.IfNoneMatch)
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
	if hdr.Get("Cache-Control") != ImmutableCacheControl {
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
		if h.Get("Cache-Control") != RevalidateCacheControl {
			t.Fatalf("%s Cache-Control = %q, want %q", path, h.Get("Cache-Control"), RevalidateCacheControl)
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
		if h.Get("Cache-Control") != ImmutableCacheControl {
			t.Fatalf("304 Cache-Control = %q", h.Get("Cache-Control"))
		}
	}

	st, _, _ := doGet("/v1/test-asset", `"different"`)
	if st != http.StatusOK {
		t.Fatalf("non-matching If-None-Match status = %d, want 200", st)
	}
}

func TestSettingsGoldenMatchesSection(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "tests", "testdata", "settings", "platform.json"))
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Name   string         `json:"name"`
		Title  string         `json:"title"`
		Schema map[string]any `json:"schema"`
		Value  map[string]any `json:"value"`
	}
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	if golden.Name != Section.Name() || golden.Title != Section.Title() {
		t.Fatalf("golden header = (%q, %q), want (%q, %q)", golden.Name, golden.Title, Section.Name(), Section.Title())
	}
	wantSchemaBytes, _ := json.Marshal(Section.Schema())
	var wantSchema map[string]any
	_ = json.Unmarshal(wantSchemaBytes, &wantSchema)
	if !reflect.DeepEqual(golden.Schema, wantSchema) {
		gotJ, _ := json.MarshalIndent(golden.Schema, "", "  ")
		wantJ, _ := json.MarshalIndent(wantSchema, "", "  ")
		t.Fatalf("golden schema mismatch:\ngot:\n%s\nwant:\n%s", gotJ, wantJ)
	}
	wantValBytes, _ := json.Marshal(Section.Defaults())
	var wantVal map[string]any
	_ = json.Unmarshal(wantValBytes, &wantVal)
	if !reflect.DeepEqual(golden.Value, wantVal) {
		t.Fatalf("golden value = %v, want %v", golden.Value, wantVal)
	}
}
