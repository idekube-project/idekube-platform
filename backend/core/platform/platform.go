// Package platform holds the settings that describe the installation as a whole.
package platform

import (
	"strings"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

type Settings struct {
	ExternalURL  string `json:"external_url" doc:"Public URL of the web UI, e.g. https://idekube.example.org. Needed for single sign-on callbacks and to send visitors of a workspace to sign in."`
	SiteName     string `json:"site_name"`
	Announcement string `json:"announcement" doc:"Shown on the sign-in page."`
}

var Section = settings.New("platform", "Platform", func() Settings { return Settings{SiteName: "IDEKube"} })

// ExternalURL is the public URL of the web UI without a trailing slash; empty
// when it is not configured.
func ExternalURL(store *settings.Store) string {
	return strings.TrimRight(Section.Of(store).ExternalURL, "/")
}

// RequireExternalURL is ExternalURL for features that cannot work without it.
func RequireExternalURL(store *settings.Store) (string, error) {
	url := ExternalURL(store)
	if url == "" {
		return "", apierr.BadRequest("external_url_unset", "platform.external_url is not configured")
	}
	return url, nil
}
