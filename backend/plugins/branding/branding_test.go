package branding

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	stdimg "image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/plugins/branding/store"
)

func TestKindDetection(t *testing.T) {
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, stdimg.NewRGBA(stdimg.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	ico := []byte{0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x10, 0x10}
	longComment := "<!-- " + strings.Repeat("license header ", 200) + " -->\n"

	cases := []struct {
		name string
		raw  []byte
		want string
	}{
		{"png", pngBuf.Bytes(), "image/png"},
		{"ico", ico, "image/x-icon"},
		{"plain svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="10"/></svg>`), "image/svg+xml"},
		{"svg with prolog and bom", append(utf8BOM, []byte("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"+longComment+"<!DOCTYPE svg PUBLIC \"-//W3C//DTD SVG 1.1//EN\" \"http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd\">\n<svg xmlns=\"http://www.w3.org/2000/svg\"><path d=\"M0 0h10v10H0z\"/></svg>")...), "image/svg+xml"},
		{"svg without xmlns", []byte(`<svg viewBox="0 0 10 10"><rect width="10" height="10"/></svg>`), "image/svg+xml"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := kind(tc.raw)
			if err != nil {
				t.Fatalf("kind() unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("kind() = %q, want %q", got, tc.want)
			}
		})
	}

	reject := []struct {
		name string
		raw  []byte
	}{
		{"empty", nil},
		{"plain text", []byte("not an image")},
		{"html wrapping svg", []byte(`<!DOCTYPE html><html><body><svg><circle r="5"/></svg></body></html>`)},
		{"text before svg", []byte(`hello <svg></svg>`)},
	}
	for _, tc := range reject {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			if got, err := kind(tc.raw); err == nil {
				t.Fatalf("kind() = %q, expected error", got)
			}
		})
	}
}

func TestSanitizeSVG_PreservesCleanVector(t *testing.T) {
	input := append(utf8BOM, []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!-- Generator: Figma -->
<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 64 64" fill="none">
  <defs>
    <linearGradient id="brandGrad" x1="0" y1="0" x2="64" y2="64">
      <stop offset="0%" stop-color="#26707f"/>
      <stop offset="100%" stop-color="#4fb3c4"/>
    </linearGradient>
    <symbol id="mark"><circle cx="32" cy="32" r="24" fill="url(#brandGrad)"/></symbol>
  </defs>
  <style>.label { fill: #ffffff; font-weight: bold; }</style>
  <use xlink:href="#mark"/>
  <text x="32" y="38" class="label" text-anchor="middle">IK</text>
</svg>`)...)

	sanitized, err := sanitizeSVG(input)
	if err != nil {
		t.Fatalf("sanitizeSVG failed: %v", err)
	}
	out := string(sanitized)

	// Re-parse to prove valid XML without duplicate xmlns declarations.
	dec := xml.NewDecoder(bytes.NewReader(sanitized))
	dec.Strict = true
	for {
		if _, err := dec.Token(); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			t.Fatalf("sanitized SVG is invalid XML: %v\n%s", err, out)
		}
	}

	for _, want := range []string{
		`xmlns="http://www.w3.org/2000/svg"`,
		`xmlns:xlink="http://www.w3.org/1999/xlink"`,
		`viewBox="0 0 64 64"`,
		`fill="url(#brandGrad)"`,
		`xlink:href="#mark"`,
		`.label { fill: #ffffff; font-weight: bold; }`,
		`>IK</text>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("sanitized SVG missing %q\nfull output:\n%s", want, out)
		}
	}
	if strings.Count(out, `xmlns="http://www.w3.org/2000/svg"`) != 1 {
		t.Errorf("duplicate xmlns attribute in %s", out)
	}
}

func TestSanitizeSVG_StripsXSSVectors(t *testing.T) {
	input := []byte(`<?xml version="1.0"?>
<?xml-stylesheet type="text/xsl" href="https://evil.example/xss.xsl"?>
<!DOCTYPE svg [<!ENTITY xxe "boom">]>
<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" onload="alert(1)" ONMOUSEOVER="evil()">
  <script>alert('xss')</script>
  <SCRIPT type="text/javascript">fetch('https://evil.example')</SCRIPT>
  <x:script xmlns:x="http://www.w3.org/1999/xhtml">alert('ns')</x:script>
  <foreignObject width="100" height="100"><body xmlns="http://www.w3.org/1999/xhtml"><img src="x" onerror="alert(2)"/></body></foreignObject>
  <iframe src="https://evil.example"></iframe>
  <style>@import url("https://evil.example/a.css"); .ok { fill: #123456; background: url(javascript:alert(3)); width: expression(alert(4)); }</style>
  <style>@im/**/port url("https://evil.example/c.css"); .obf { background: u/**/rl(javascript:alert(11)); width: exp/**/ression(alert(12)); }</style>
  <style>\69 mport "https://evil.example/d.css"; .esc { background: \75 rl(javascript:alert(13)); }</style>
  <a xlink:href="&#x6a;avascript:alert(5)" onclick="alert(6)"><rect width="10" height="10" fill="#000"/></a>
  <a href="  java	script:alert(7)"><circle r="5"/></a>
  <a href="data:text/html,&lt;script&gt;alert(8)&lt;/script&gt;"><line x1="0" y1="0" x2="10" y2="10"/></a>
  <image href="data:image/svg+xml;base64,PHNjcmlwdD4=" width="10" height="10"/>
  <image href="data:image/png;base64,iVBORw0KGgo=" width="10" height="10"/>
  <set attributeName="onbegin" to="alert(9)"/>
  <animate attributeName="href" to="javascript:alert(10)"/>
</svg>`)

	sanitized, err := sanitizeSVG(input)
	if err != nil {
		t.Fatalf("sanitizeSVG failed: %v", err)
	}
	out := string(sanitized)
	lower := strings.ToLower(out)

	for _, forbidden := range []string{
		"<script",
		"alert(",
		"onload",
		"onmouseover",
		"onclick",
		"onerror",
		"onbegin",
		"foreignobject",
		"<iframe",
		"xml-stylesheet",
		"doctype",
		"javascript:",
		"data:text/html",
		"data:image/svg",
		"@import",
		"expression(",
		"evil.example",
	} {
		if strings.Contains(lower, forbidden) {
			t.Errorf("sanitized SVG still contains forbidden token %q\noutput:\n%s", forbidden, out)
		}
	}

	// Clean shapes and safe raster data URI should survive.
	for _, want := range []string{
		`<rect width="10" height="10" fill="#000"></rect>`,
		`data:image/png;base64,iVBORw0KGgo=`,
		`.ok { fill: #123456;`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("sanitized SVG lost safe content %q\noutput:\n%s", want, out)
		}
	}
}

func TestSanitizeSVG_RejectsMalformedOrNonSVG(t *testing.T) {
	for _, raw := range []string{
		"",
		"<html><body></body></html>",
		"<svg><unclosed></svg>",
		"<svg>",
		"<svg></svg><g/>",
		"<svg></svg><svg></svg>",
		"<svg></svg>trailing",
	} {
		if _, err := sanitizeSVG([]byte(raw)); err == nil {
			t.Errorf("sanitizeSVG(%q) expected error", raw)
		}
	}
	if _, err := sanitizeSVG([]byte("<svg></svg>\n  ")); err != nil {
		t.Errorf("sanitizeSVG with trailing whitespace failed: %v", err)
	}
}

func TestSettingsCDNURL(t *testing.T) {
	// NormalizeDoc trims whitespace and trailing slashes.
	doc := Settings{}.NormalizeDoc(settings.Doc{"cdn_url": "  https://cdn.example.com/assets///  "})
	if doc["cdn_url"] != "https://cdn.example.com/assets" {
		t.Fatalf("normalized cdn_url = %q", doc["cdn_url"])
	}

	valid := []string{
		"",
		"https://cdn.example.com",
		"http://cdn.local:8080",
		"https://cdn.example.com/prefix",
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
		"https://cdn.example.com#section",
		"https://cdn.example.com/has space",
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
}

func TestCDNOriginResponseAndHTTP304(t *testing.T) {
	digest := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	row := store.BrandingImage{
		Name:        "logo",
		ContentType: "image/svg+xml",
		Data:        []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`),
		Digest:      digest,
	}

	if got := imageURL("https://cdn.example.com", "logo", digest); got != "https://cdn.example.com/v1/branding/images/logo?v=0123456789abcdef" {
		t.Fatalf("imageURL with CDN = %q", got)
	}
	if got := imageURL("", "logo", digest); got != "/v1/branding/images/logo?v=0123456789abcdef" {
		t.Fatalf("imageURL without CDN = %q", got)
	}

	a := api.New(nil, settings.NewStore(nil, ""), &apierr.Errors{}, "1")
	api.Register(a, api.Operation(http.MethodGet, "/v1/branding/images/{name}", "get_branding_image", "branding"), api.Public,
		func(_ context.Context, _ *api.Request, in *imageGetIn) (*imageOut, error) {
			return buildImageResponse(row, in.Version, in.IfNoneMatch), nil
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

	// 1. Matching ?v= gets immutable caching, strong ETag, CORS, CORP, Vary, CSP, nosniff.
	status, hdr, body := doGet("/v1/branding/images/logo?v="+digest[:16], "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if hdr.Get("ETag") != `"`+digest+`"` {
		t.Fatalf("ETag = %q", hdr.Get("ETag"))
	}
	if hdr.Get("Cache-Control") != immutableCacheControl {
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
	if hdr.Get("Content-Security-Policy") != svgCSP {
		t.Fatalf("CSP = %q", hdr.Get("Content-Security-Policy"))
	}
	if hdr.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", hdr.Get("X-Content-Type-Options"))
	}
	if !bytes.Equal(body, row.Data) {
		t.Fatalf("body mismatch: %q", body)
	}

	// 2. Unversioned and stale ?v= receive short revalidating cache headers.
	for _, path := range []string{"/v1/branding/images/logo", "/v1/branding/images/logo?v=stale00000000000"} {
		_, h, _ := doGet(path, "")
		if h.Get("Cache-Control") != revalidateCacheControl {
			t.Fatalf("%s Cache-Control = %q, want %q", path, h.Get("Cache-Control"), revalidateCacheControl)
		}
	}

	// 3. Matching If-None-Match (strong, weak W/, list, *) returns 304 with empty body.
	for _, inm := range []string{`"` + digest + `"`, `W/"` + digest + `"`, `"other", W/"` + digest + `"`, `*`} {
		st, h, b := doGet("/v1/branding/images/logo?v="+digest[:16], inm)
		if st != http.StatusNotModified {
			t.Fatalf("If-None-Match=%s: status = %d, want 304", inm, st)
		}
		if len(b) != 0 {
			t.Fatalf("If-None-Match=%s: expected empty body, got %d bytes", inm, len(b))
		}
		if h.Get("ETag") != `"`+digest+`"` {
			t.Fatalf("304 ETag = %q", h.Get("ETag"))
		}
		if h.Get("Cache-Control") != immutableCacheControl {
			t.Fatalf("304 Cache-Control = %q", h.Get("Cache-Control"))
		}
	}

	// 4. Non-matching If-None-Match returns 200.
	st, _, _ := doGet("/v1/branding/images/logo", `"different"`)
	if st != http.StatusOK {
		t.Fatalf("non-matching If-None-Match status = %d, want 200", st)
	}
}

func TestSettingsGoldenMatchesSection(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "tests", "testdata", "settings", "branding.json"))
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

func TestBuildPublicExposesLogoTypeAndFaviconType(t *testing.T) {
	digest := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	got := buildPublic(
		Settings{Primary: "#aa3300", PrimaryDark: "#ff9966", CDNURL: "https://cdn.example.com/"},
		[]store.VersionsRow{
			{Name: "logo", ContentType: "image/svg+xml", Digest: digest},
			{Name: "favicon", ContentType: "image/png", Digest: digest},
			{Name: "login_background", ContentType: "image/webp", Digest: digest},
			{Name: "background", ContentType: "image/jpeg", Digest: digest},
		},
	)
	if got.Logo != "https://cdn.example.com/v1/branding/images/logo?v=0123456789abcdef" {
		t.Fatalf("Logo = %q", got.Logo)
	}
	if got.LogoType != "image/svg+xml" {
		t.Fatalf("LogoType = %q, want image/svg+xml", got.LogoType)
	}
	if got.Favicon != "https://cdn.example.com/v1/branding/images/favicon?v=0123456789abcdef" {
		t.Fatalf("Favicon = %q", got.Favicon)
	}
	if got.FaviconType != "image/png" {
		t.Fatalf("FaviconType = %q, want image/png", got.FaviconType)
	}

	empty := buildPublic(Settings{}, nil)
	if empty.LogoType != "" || empty.FaviconType != "" {
		t.Fatalf("expected empty types when no images set, got logo=%q favicon=%q", empty.LogoType, empty.FaviconType)
	}
	raw, err := json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "logo_type") || strings.Contains(string(raw), "favicon_type") {
		t.Fatalf("expected logo_type and favicon_type omitted when empty, got %s", raw)
	}
}
