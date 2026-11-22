package api

import (
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"strings"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/security"
)

// FlowCookie binds a flow that leaves for another site and comes back, an
// OAuth authorization say, to the browser that started it. The flow's state
// keeps the digest of a secret the cookie holds, and the way back checks it:
// without that, a link to a flow someone started would finish in whichever
// browser opened it, for whoever started it.
const FlowCookie = "idekube_flow"

// Flow begins binding a flow: the cookie to send to the browser that starts
// it, and what the flow's state keeps to check it with Bound.
func Flow(externalURL string, ttl time.Duration) (cookie http.Cookie, bound string) {
	secret := security.Token(24)
	return http.Cookie{
		Name: FlowCookie, Value: secret, Path: "/v1", MaxAge: int(ttl.Seconds()),
		HttpOnly: true, Secure: strings.HasPrefix(externalURL, "https:"), SameSite: http.SameSiteLaxMode,
	}, base64.RawURLEncoding.EncodeToString(security.Digest(secret))
}

// Bound tells whether the cookie a browser came back with is the one that
// began the flow whose state keeps bound.
func Bound(cookie, bound string) bool {
	got := base64.RawURLEncoding.EncodeToString(security.Digest(cookie))
	return cookie != "" && subtle.ConstantTimeCompare([]byte(got), []byte(bound)) == 1
}
