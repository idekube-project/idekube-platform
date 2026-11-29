// Package platform holds the settings that describe the installation as a whole.
package platform

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

type Settings struct {
	ExternalURL        string   `json:"external_url" doc:"Public URL of the web UI, e.g. https://idekube.example.org. Needed for single sign-on callbacks and to send visitors of a workspace to sign in."`
	CDNURL             string   `json:"cdn_url" doc:"Optional CDN origin URL for public static assets such as branding images and user avatars, e.g. https://cdn.example.com; empty serves from the platform origin."`
	SiteName           string   `json:"site_name"`
	Announcement       string   `json:"announcement" doc:"Shown on the sign-in page."`
	CORSAllowedOrigins []string `json:"cors_allowed_origins" advanced:"true" doc:"Optional exact http:// or https:// origins allowed to make cross-origin API requests with Bearer tokens (no wildcards, paths, queries, or fragments); empty disables API CORS."`
}

// NormalizeDoc trims whitespace and trailing slashes from cdn_url.
func (s Settings) NormalizeDoc(doc settings.Doc) settings.Doc {
	raw, ok := doc["cdn_url"].(string)
	if !ok {
		return doc
	}
	trimmed := normalizeCDNURL(raw)
	if trimmed == raw {
		return doc
	}
	out := maps.Clone(doc)
	out["cdn_url"] = trimmed
	return out
}

func (s Settings) Validate() error {
	if err := validateCDNURL(s.CDNURL); err != nil {
		return err
	}
	for _, origin := range s.CORSAllowedOrigins {
		if err := validateCORSOrigin(origin); err != nil {
			return err
		}
	}
	return nil
}

func validateCDNURL(raw string) error {
	if raw == "" {
		return nil
	}
	if strings.ContainsAny(raw, " \t\r\n\"'\\()<>") {
		return fmt.Errorf("cdn_url must be a valid http or https URL without whitespace or unsafe characters")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf("cdn_url must be an http:// or https:// URL with a host")
	}
	if u.User != nil {
		return fmt.Errorf("cdn_url must not contain credentials")
	}
	if u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, "?#") {
		return fmt.Errorf("cdn_url must not contain a query string or fragment")
	}
	return nil
}

func validateCORSOrigin(raw string) error {
	if raw == "" {
		return fmt.Errorf("cors_allowed_origins entries must not be empty")
	}
	if strings.Contains(raw, "*") {
		return fmt.Errorf("cors_allowed_origins entry %q must not contain wildcards", raw)
	}
	if strings.ContainsAny(raw, " \t\r\n\"'\\()<>?#") {
		return fmt.Errorf("cors_allowed_origins entry %q must be an exact http:// or https:// origin without path, query, fragment, or whitespace", raw)
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("cors_allowed_origins entry %q contains control characters", raw)
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf("cors_allowed_origins entry %q must be an exact http:// or https:// origin", raw)
	}
	if u.User != nil {
		return fmt.Errorf("cors_allowed_origins entry %q must not contain credentials", raw)
	}
	if u.Path != "" || u.RawPath != "" || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("cors_allowed_origins entry %q must not contain a path, query string, or fragment", raw)
	}
	if strings.HasSuffix(u.Host, ":") {
		return fmt.Errorf("cors_allowed_origins entry %q has an empty port", raw)
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("cors_allowed_origins entry %q has an invalid port", raw)
		}
	}
	canonical := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
	if raw != canonical {
		return fmt.Errorf("cors_allowed_origins entry %q must be a canonical lowercase origin (%s)", raw, canonical)
	}
	return nil
}

func normalizeCDNURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

var Section = settings.New("platform", "Platform", func() Settings {
	return Settings{SiteName: "IDEKube", CORSAllowedOrigins: []string{}}
})

// AllowsCORSOrigin reports whether origin is listed in platform.cors_allowed_origins.
func AllowsCORSOrigin(store *settings.Store, origin string) bool {
	if origin == "" || !store.Has(Section.Name()) {
		return false
	}
	return slices.Contains(Section.Of(store).CORSAllowedOrigins, origin)
}

// ExternalURL is the public URL of the web UI without a trailing slash; empty
// when it is not configured.
func ExternalURL(store *settings.Store) string {
	return strings.TrimRight(Section.Of(store).ExternalURL, "/")
}

// RequireExternalURL is ExternalURL for features that cannot work without it.
func RequireExternalURL(store *settings.Store) (string, error) {
	u := ExternalURL(store)
	if u == "" {
		return "", apierr.BadRequest("external_url_unset", "platform external URL is not configured")
	}
	return u, nil
}

// CDNURL is the configured CDN origin URL without a trailing slash; empty when
// public static assets are served directly from the platform origin.
func CDNURL(store *settings.Store) string {
	if store == nil {
		return ""
	}
	return normalizeCDNURL(Section.Of(store).CDNURL)
}

// AssetURL prefixes path with CDNURL(store) when a CDN is configured, or
// returns path unchanged otherwise.
func AssetURL(store *settings.Store, path string) string {
	if path == "" {
		return ""
	}
	base := CDNURL(store)
	if base == "" {
		return path
	}
	return base + "/" + strings.TrimLeft(path, "/")
}
