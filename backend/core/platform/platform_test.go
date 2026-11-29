package platform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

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

func TestSettingsCORSAllowedOrigins(t *testing.T) {
	valid := [][]string{
		nil,
		{},
		{"https://app.example.com"},
		{"http://localhost:3000", "https://[::1]:8443", "https://portal.example.edu:8443"},
	}
	for _, origins := range valid {
		if err := (Settings{CORSAllowedOrigins: origins}).Validate(); err != nil {
			t.Errorf("Validate(%v) unexpected error: %v", origins, err)
		}
	}

	invalid := []string{
		"",
		"*",
		"https://*",
		"https://*.example.com",
		"https://app.example.com/",
		"https://app.example.com/path",
		"https://app.example.com?a=1",
		"https://app.example.com?",
		"https://app.example.com#frag",
		"https://app.example.com#",
		"https://user:pass@app.example.com",
		"ftp://app.example.com",
		"javascript:alert(1)",
		"null",
		"app.example.com",
		"https://",
		"https://app.example.com:",
		"https://app.example.com:0",
		"https://app.example.com:70000",
		"HTTPS://app.example.com",
		"https://App.Example.com",
		" https://app.example.com",
		"https://app.example.com ",
		"https://app.example.com\n",
		"https://app.example.com\x00",
	}
	for _, origin := range invalid {
		if err := (Settings{CORSAllowedOrigins: []string{origin}}).Validate(); err == nil {
			t.Errorf("Validate(%q) expected error", origin)
		}
	}

	// AllowsCORSOrigin safely handles nil stores, unregistered sections, and exact matching.
	if AllowsCORSOrigin(nil, "https://app.example.com") {
		t.Fatal("nil store must not allow any origin")
	}
	unregistered := settings.NewStore(nil, "")
	if AllowsCORSOrigin(unregistered, "https://app.example.com") {
		t.Fatal("unregistered platform section must not allow any origin")
	}
	st := settings.NewStore(nil, "")
	if err := st.Register(settings.New("platform", "Platform", func() Settings {
		return Settings{CORSAllowedOrigins: []string{"https://app.example.com", "http://localhost:3000"}}
	})); err != nil {
		t.Fatal(err)
	}
	if !AllowsCORSOrigin(st, "https://app.example.com") || !AllowsCORSOrigin(st, "http://localhost:3000") {
		t.Fatal("expected exact configured origins to be allowed")
	}
	for _, denied := range []string{"", "https://app.example.com/", "http://app.example.com", "https://evil.example.com", "*"} {
		if AllowsCORSOrigin(st, denied) {
			t.Errorf("AllowsCORSOrigin(%q) = true, want false", denied)
		}
	}
}
