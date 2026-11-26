// Package platform holds the settings that describe the installation as a whole.
package platform

import (
	"fmt"
	"maps"
	"net/url"
	"strings"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

type Settings struct {
	ExternalURL  string `json:"external_url" doc:"Public URL of the web UI, e.g. https://idekube.example.org. Needed for single sign-on callbacks and to send visitors of a workspace to sign in."`
	CDNURL       string `json:"cdn_url" doc:"Optional CDN origin URL for public static assets such as branding images and user avatars, e.g. https://cdn.example.com; empty serves from the platform origin."`
	SiteName     string `json:"site_name"`
	Announcement string `json:"announcement" doc:"Shown on the sign-in page."`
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
	if s.CDNURL == "" {
		return nil
	}
	if strings.ContainsAny(s.CDNURL, " \t\r\n\"'\\()<>") {
		return fmt.Errorf("cdn_url must be a valid http or https URL without whitespace or unsafe characters")
	}
	u, err := url.Parse(s.CDNURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf("cdn_url must be an http:// or https:// URL with a host")
	}
	if u.User != nil {
		return fmt.Errorf("cdn_url must not contain credentials")
	}
	if u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(s.CDNURL, "?#") {
		return fmt.Errorf("cdn_url must not contain a query string or fragment")
	}
	return nil
}

func normalizeCDNURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

var Section = settings.New("platform", "Platform", func() Settings { return Settings{SiteName: "IDEKube"} })

// ExternalURL is the public URL of the web UI without a trailing slash; empty
// when it is not configured.
func ExternalURL(store *settings.Store) string {
	return strings.TrimRight(Section.Of(store).ExternalURL, "/")
}

// RequireExternalURL is ExternalURL for features that cannot work without it.
func RequireExternalURL(store *settings.Store) (string, error) {
	u := ExternalURL(store)
	if u == "" {
		return "", apierr.BadRequest("external_url_unset", "platform.external_url is not configured")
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
