package mockscm

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/idekube-project/idekube-platform/internal/testsupport/mockhttp"
)

type grant struct {
	request AuthorizationRequest
	login   string
	expires time.Time
	used    bool
}

type token struct {
	access   string
	refresh  string
	login    string
	scope    string
	clientID string
	// expires is zero for tokens that never expire.
	expires time.Time
}

// issue records a new token; the caller holds s.mu.
func (s *Server) issue(login, scope, clientID string) *token {
	prefix := map[Flavor]string{GitHub: "gho_", GitLab: "glpat-"}[s.flavor]
	tok := &token{access: mockhttp.Token(prefix), login: login, scope: scope, clientID: clientID}
	if s.config.TokenTTL > 0 {
		tok.expires = s.config.Clock().Add(s.config.TokenTTL)
		tok.refresh = mockhttp.Token("refresh-")
		s.refresh[tok.refresh] = tok
	}
	s.access[tok.access] = tok
	return tok
}

// oauthError is a failed authorization or token request; status is the HTTP status GitLab would send.
type oauthError struct {
	status      int
	code        string
	description string
}

func (e *oauthError) Error() string {
	return e.code + ": " + e.description
}

// authorize checks an authorization request and asks for consent; it returns the parameters of the redirect back to
// the client, or an error page message when the client or redirect URI is unknown. A request the server rejects for its
// response_type (responseTypeOK false) is returned to the client as unsupported_response_type.
func (s *Server) authorize(req AuthorizationRequest, responseTypeOK bool) (url.Values, string) {
	s.mu.Lock()
	client, known := s.clients[req.ClientID]
	consent := s.consent
	s.mu.Unlock()
	if !known || !slices.Contains(client.RedirectURIs, req.RedirectURI) {
		return nil, "unknown client_id or unregistered redirect_uri"
	}
	if req.CodeChallenge != "" && req.CodeChallengeMethod == "" {
		req.CodeChallengeMethod = mockhttp.PKCEMethodPlain
	}
	decision := Consent{Error: "access_denied", ErrorDescription: "no user to authorize"}
	switch {
	case !responseTypeOK:
		decision = Consent{Error: "unsupported_response_type", ErrorDescription: "only response_type=code is supported"}
	case consent != nil:
		decision = consent(req)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if decision.Error == "" && s.users[decision.Login] == nil {
		decision = Consent{Error: "access_denied", ErrorDescription: "unknown user " + decision.Login}
	}
	params := url.Values{}
	if req.State != "" {
		params.Set("state", req.State)
	}
	if decision.Error != "" {
		params.Set("error", decision.Error)
		params.Set("error_description", decision.ErrorDescription)
		return params, ""
	}
	code := mockhttp.Token("")
	s.codes[code] = &grant{request: req, login: decision.Login, expires: s.config.Clock().Add(s.config.CodeTTL)}
	params.Set("code", code)
	return params, ""
}

// exchange runs the token request of grant type authorization_code or refresh_token and returns the grant type.
func (s *Server) exchange(r *http.Request) (*token, string, *oauthError) {
	params, err := requestParams(r)
	if err != nil {
		return nil, "", &oauthError{http.StatusBadRequest, "invalid_request", err.Error()}
	}
	grantType := params.Get("grant_type")
	if grantType == "" {
		grantType = grantAuthorizationCd
	}
	tok, oerr := s.redeem(r, params, grantType)
	return tok, grantType, oerr
}

func (s *Server) redeem(r *http.Request, params url.Values, grantType string) (*token, *oauthError) {
	clientID, secret, basic := r.BasicAuth()
	if !basic {
		clientID, secret = params.Get("client_id"), params.Get("client_secret")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	client, known := s.clients[clientID]
	if !known || client.Secret != secret {
		return nil, &oauthError{http.StatusUnauthorized, "invalid_client", "client authentication failed"}
	}
	now := s.config.Clock()
	switch grantType {
	case grantRefreshToken:
		old := s.refresh[params.Get("refresh_token")]
		if old == nil || old.clientID != clientID {
			return nil, &oauthError{http.StatusBadRequest, "invalid_grant", "the refresh token is unknown, used, or issued to another client"}
		}
		delete(s.refresh, old.refresh)
		delete(s.access, old.access)
		return s.issue(old.login, old.scope, clientID), nil
	case grantAuthorizationCd:
		g := s.codes[params.Get("code")]
		if g == nil || g.used || !now.Before(g.expires) || g.request.ClientID != clientID {
			return nil, &oauthError{http.StatusBadRequest, "invalid_grant", "the code is unknown, expired, used, or issued to another client"}
		}
		g.used = true
		if uri := params.Get("redirect_uri"); uri != "" && uri != g.request.RedirectURI {
			return nil, &oauthError{http.StatusBadRequest, "invalid_grant", "redirect_uri does not match the authorization request"}
		}
		if g.request.CodeChallenge != "" {
			if err := mockhttp.VerifyPKCE(g.request.CodeChallengeMethod, g.request.CodeChallenge, params.Get("code_verifier")); err != nil {
				return nil, &oauthError{http.StatusBadRequest, "invalid_grant", err.Error()}
			}
		}
		return s.issue(g.login, g.request.Scope, clientID), nil
	default:
		return nil, &oauthError{http.StatusBadRequest, "unsupported_grant_type", "grant_type " + grantType + " is not supported"}
	}
}

// requestParams reads a form or JSON request body, both of which GitHub and GitLab accept.
func requestParams(r *http.Request) (url.Values, error) {
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		if err := r.ParseForm(); err != nil {
			return nil, err
		}
		return r.PostForm, nil
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("decode JSON body: %w", err)
	}
	params := url.Values{}
	for key, value := range body {
		params.Set(key, fmt.Sprint(value))
	}
	return params, nil
}

// authenticated returns the user of a valid access token, or nil.
func (s *Server) authenticated(value string) *User {
	s.mu.Lock()
	defer s.mu.Unlock()
	tok := s.access[value]
	if tok == nil || (!tok.expires.IsZero() && !s.config.Clock().Before(tok.expires)) {
		return nil
	}
	return s.users[tok.login]
}

func (s *Server) scopeOf(value string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tok := s.access[value]; tok != nil {
		return tok.scope
	}
	return ""
}
