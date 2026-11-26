package platform

import (
	"fmt"
	"net/http"
	"strings"
)

const (
	ImmutableCacheControl  = "public, max-age=31536000, immutable"
	RevalidateCacheControl = "public, max-age=60, must-revalidate"
)

// PublicAsset is a Huma response carrying a public, CDN-cacheable static asset
// with strong ETag / 304 Not Modified handling and cross-origin headers.
type PublicAsset struct {
	Status       int
	ContentType  string `header:"Content-Type"`
	ETag         string `header:"ETag"`
	CacheControl string `header:"Cache-Control"`
	Vary         string `header:"Vary"`
	CORSOrigin   string `header:"Access-Control-Allow-Origin"`
	CORP         string `header:"Cross-Origin-Resource-Policy"`
	Policy       string `header:"Content-Security-Policy"`
	Sniffed      string `header:"X-Content-Type-Options"`
	Body         []byte
}

// NewPublicAsset builds a CDN-origin response for a public static asset.
// digest is quoted into a strong ETag ("<digest>"). When immutable is true
// (e.g. a matching ?v= query parameter), Cache-Control is set to
// ImmutableCacheControl; otherwise RevalidateCacheControl is used so caches do
// not pin unversioned or stale URLs. A matching If-None-Match returns 304 with
// an empty body.
func NewPublicAsset(contentType string, body []byte, digest string, immutable bool, ifNoneMatch string) PublicAsset {
	etag := fmt.Sprintf("%q", digest)
	cacheControl := RevalidateCacheControl
	if immutable {
		cacheControl = ImmutableCacheControl
	}
	out := PublicAsset{
		Status:       http.StatusOK,
		ETag:         etag,
		CacheControl: cacheControl,
		Vary:         "Origin",
		CORSOrigin:   "*",
		CORP:         "cross-origin",
		Sniffed:      "nosniff",
	}
	if ETagMatches(ifNoneMatch, etag) {
		out.Status = http.StatusNotModified
		return out
	}
	out.ContentType = contentType
	out.Body = body
	return out
}

// ETagMatches implements RFC 9110 §13.1.2 If-None-Match weak comparison against
// a quoted ETag such as `"<sha256>"`.
func ETagMatches(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	if header == "*" {
		return true
	}
	want := strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	for part := range strings.SplitSeq(header, ",") {
		tag := strings.TrimSpace(part)
		tag = strings.TrimPrefix(tag, "W/")
		if tag == want {
			return true
		}
	}
	return false
}
