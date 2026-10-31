package mockidp

import (
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/idekube-project/idekube-platform/internal/testsupport/mockhttp"
)

const (
	scopeOpenID  = "openid"
	scopeEmail   = "email"
	scopeProfile = "profile"
	scopeGroups  = "groups"
)

func (p *Provider) discovery(w http.ResponseWriter, _ *http.Request) {
	mockhttp.WriteJSON(w, http.StatusOK, map[string]any{
		"issuer":                                p.issuer,
		"authorization_endpoint":                p.issuer + authorizePath,
		"token_endpoint":                        p.issuer + tokenPath,
		"userinfo_endpoint":                     p.issuer + userinfoPath,
		"jwks_uri":                              p.issuer + jwksPath,
		"end_session_endpoint":                  p.issuer + endSessionPath,
		"response_types_supported":              []string{"code"},
		"response_modes_supported":              []string{"query"},
		"grant_types_supported":                 []string{"authorization_code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{string(p.config.Algorithm)},
		"scopes_supported":                      []string{scopeOpenID, scopeEmail, scopeProfile, scopeGroups},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post", "none"},
		"code_challenge_methods_supported":      []string{mockhttp.PKCEMethodS256, mockhttp.PKCEMethodPlain},
		"claims_supported": []string{
			"iss", "sub", "aud", "exp", "iat", "auth_time", "nonce", "amr",
			"email", "email_verified", "name", "preferred_username", "groups",
		},
	})
}

func (p *Provider) jwks(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	keys := slices.Clone(p.keys)
	p.mu.Unlock()
	set := make([]map[string]any, 0, len(keys))
	for _, key := range keys {
		jwk, err := key.jwk()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		set = append(set, jwk)
	}
	mockhttp.WriteJSON(w, http.StatusOK, map[string]any{"keys": set})
}

// authorize answers like a provider whose user has a session: it consents at once and redirects back to the client.
// Requests with an unknown client or redirect URI get an error page, never a redirect.
func (p *Provider) authorize(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	req := AuthorizationRequest{
		ClientID:            query.Get("client_id"),
		RedirectURI:         query.Get("redirect_uri"),
		Scope:               query.Get("scope"),
		State:               query.Get("state"),
		Nonce:               query.Get("nonce"),
		CodeChallenge:       query.Get("code_challenge"),
		CodeChallengeMethod: query.Get("code_challenge_method"),
		Query:               query,
	}
	p.mu.Lock()
	client, known := p.clients[req.ClientID]
	consent := p.consent
	p.mu.Unlock()
	if !known || !slices.Contains(client.RedirectURIs, req.RedirectURI) {
		http.Error(w, "unknown client_id or unregistered redirect_uri", http.StatusBadRequest)
		return
	}
	if req.CodeChallenge != "" && req.CodeChallengeMethod == "" {
		req.CodeChallengeMethod = mockhttp.PKCEMethodPlain
	}
	switch {
	case query.Get("response_type") != "code":
		redirectError(w, r, req, "unsupported_response_type", "only the authorization code flow is supported")
		return
	case !hasScope(req.Scope, scopeOpenID):
		redirectError(w, r, req, "invalid_scope", "the openid scope is required")
		return
	case req.CodeChallenge == "" && !p.config.AllowNoPKCE:
		redirectError(w, r, req, "invalid_request", "code_challenge is required")
		return
	case req.CodeChallenge != "" && req.CodeChallengeMethod != mockhttp.PKCEMethodS256 && req.CodeChallengeMethod != mockhttp.PKCEMethodPlain:
		redirectError(w, r, req, "invalid_request", "unsupported code_challenge_method")
		return
	}
	decision := consent(req)
	if decision.Error != "" {
		redirectError(w, r, req, decision.Error, decision.ErrorDescription)
		return
	}
	now := p.config.Clock()
	code := mockhttp.Token("")
	p.mu.Lock()
	p.codes[code] = &grant{request: req, user: decision.User, authTime: now, expires: now.Add(p.config.CodeTTL)}
	p.mu.Unlock()
	params := url.Values{"code": {code}}
	if req.State != "" {
		params.Set("state", req.State)
	}
	mockhttp.Redirect(w, r, req.RedirectURI, params)
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		tokenError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if grantType := r.PostForm.Get("grant_type"); grantType != "authorization_code" {
		tokenError(w, http.StatusBadRequest, "unsupported_grant_type", "grant_type "+grantType+" is not supported")
		return
	}
	clientID, secret, basic, err := clientCredentials(r)
	if err != nil {
		tokenError(w, http.StatusUnauthorized, "invalid_client", err.Error())
		return
	}
	now := p.config.Clock()
	p.mu.Lock()
	defer p.mu.Unlock()
	client, known := p.clients[clientID]
	if !known || client.Secret != secret {
		if basic {
			w.Header().Set("WWW-Authenticate", `Basic realm="mockidp"`)
		}
		tokenError(w, http.StatusUnauthorized, "invalid_client", "client authentication failed")
		return
	}
	g := p.codes[r.PostForm.Get("code")]
	if g == nil || g.used || !now.Before(g.expires) || g.request.ClientID != clientID {
		tokenError(w, http.StatusBadRequest, "invalid_grant", "the code is unknown, expired, used, or issued to another client")
		return
	}
	g.used = true
	if r.PostForm.Get("redirect_uri") != g.request.RedirectURI {
		tokenError(w, http.StatusBadRequest, "invalid_grant", "redirect_uri does not match the authorization request")
		return
	}
	verifier := r.PostForm.Get("code_verifier")
	if g.request.CodeChallenge != "" {
		if err := mockhttp.VerifyPKCE(g.request.CodeChallengeMethod, g.request.CodeChallenge, verifier); err != nil {
			tokenError(w, http.StatusBadRequest, "invalid_grant", err.Error())
			return
		}
	} else if verifier != "" {
		tokenError(w, http.StatusBadRequest, "invalid_grant", "code_verifier without a code_challenge")
		return
	}
	idToken, err := p.keys[0].sign(p.idTokenClaims(g, now))
	if err != nil {
		tokenError(w, http.StatusInternalServerError, "server_error", err.Error())
		return
	}
	accessToken := mockhttp.Token("")
	p.tokens[accessToken] = &grant{request: g.request, user: g.user, authTime: g.authTime, expires: now.Add(p.config.TokenTTL)}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	mockhttp.WriteJSON(w, http.StatusOK, map[string]any{
		"access_token": accessToken,
		"token_type":   "Bearer",
		"expires_in":   int64(p.config.TokenTTL / time.Second),
		"id_token":     idToken,
		"scope":        g.request.Scope,
	})
}

func (p *Provider) idTokenClaims(g *grant, now time.Time) map[string]any {
	claims := userClaims(g.user, g.request.Scope)
	claims["iss"] = p.issuer
	claims["aud"] = g.request.ClientID
	claims["iat"] = now.Unix()
	claims["exp"] = now.Add(p.config.TokenTTL).Unix()
	claims["auth_time"] = g.authTime.Unix()
	if g.request.Nonce != "" {
		claims["nonce"] = g.request.Nonce
	}
	if len(g.user.AMR) > 0 {
		claims["amr"] = g.user.AMR
	}
	return claims
}

func (p *Provider) userinfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	p.mu.Lock()
	g := p.tokens[token]
	p.mu.Unlock()
	if !ok || g == nil || !p.config.Clock().Before(g.expires) {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	mockhttp.WriteJSON(w, http.StatusOK, userClaims(g.user, g.request.Scope))
}

func (p *Provider) endSession(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	target := query.Get("post_logout_redirect_uri")
	if target == "" {
		_, _ = w.Write([]byte("signed out"))
		return
	}
	p.mu.Lock()
	registered := false
	for _, client := range p.clients {
		registered = registered || slices.Contains(client.PostLogoutRedirectURIs, target)
	}
	p.mu.Unlock()
	if !registered {
		http.Error(w, "unregistered post_logout_redirect_uri", http.StatusBadRequest)
		return
	}
	params := url.Values{}
	if state := query.Get("state"); state != "" {
		params.Set("state", state)
	}
	mockhttp.Redirect(w, r, target, params)
}

// clientCredentials reads client_secret_basic, whose parts are form-encoded before joining (RFC 6749 §2.3.1), or
// client_secret_post and none from the form.
func clientCredentials(r *http.Request) (id, secret string, basic bool, err error) {
	id, secret, basic = r.BasicAuth()
	if !basic {
		return r.PostForm.Get("client_id"), r.PostForm.Get("client_secret"), false, nil
	}
	if id, err = url.QueryUnescape(id); err != nil {
		return "", "", true, err
	}
	if secret, err = url.QueryUnescape(secret); err != nil {
		return "", "", true, err
	}
	return id, secret, true, nil
}

// userClaims are the user's claims that the granted scopes release; extra claims never replace protocol claims.
func userClaims(user User, scope string) map[string]any {
	claims := maps.Clone(user.Claims)
	if claims == nil {
		claims = map[string]any{}
	}
	claims["sub"] = user.Subject
	if hasScope(scope, scopeEmail) {
		if user.Email != "" {
			claims["email"] = user.Email
		}
		if user.EmailVerified != nil {
			claims["email_verified"] = *user.EmailVerified
		}
	}
	if hasScope(scope, scopeProfile) {
		if user.Name != "" {
			claims["name"] = user.Name
		}
		if user.PreferredUsername != "" {
			claims["preferred_username"] = user.PreferredUsername
		}
	}
	if hasScope(scope, scopeGroups) && user.Groups != nil {
		claims["groups"] = user.Groups
	}
	return claims
}

func hasScope(scope, want string) bool {
	return slices.Contains(strings.Fields(scope), want)
}

func redirectError(w http.ResponseWriter, r *http.Request, req AuthorizationRequest, code, description string) {
	mockhttp.RedirectError(w, r, req.RedirectURI, req.State, code, description)
}

func tokenError(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Cache-Control", "no-store")
	mockhttp.WriteJSON(w, status, map[string]string{"error": code, "error_description": description})
}
