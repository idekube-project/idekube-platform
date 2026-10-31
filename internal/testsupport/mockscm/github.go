package mockscm

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/idekube-project/idekube-platform/internal/testsupport/mockhttp"
)

const (
	githubAPIPrefix = "/api/v3"
	githubDocsURL   = "https://docs.github.com/rest"
	githubPerPage   = 30
)

func (s *Server) githubRoutes(handle func(string, Endpoint, http.HandlerFunc)) {
	handle("GET /login/oauth/authorize", EndpointAuthorize, s.githubAuthorize)
	handle("POST /login/oauth/access_token", EndpointToken, s.githubToken)
	handle("GET "+githubAPIPrefix+"/user", EndpointUser, s.githubUser)
	handle("GET "+githubAPIPrefix+"/user/emails", EndpointUserEmails, s.githubEmails)
	handle("GET "+githubAPIPrefix+"/user/repos", EndpointRepositories, s.githubRepositories)
	handle("GET "+githubAPIPrefix+"/repos/{owner}/{repo}", EndpointRepository, s.githubRepository)
	handle("GET "+githubAPIPrefix+"/repos/{owner}/{repo}/branches", EndpointBranches, s.githubBranches)
}

// githubAuthorize defaults redirect_uri to the client's first callback URL, as GitHub does.
func (s *Server) githubAuthorize(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	req := AuthorizationRequest{
		ClientID: query.Get("client_id"), RedirectURI: query.Get("redirect_uri"), Scope: query.Get("scope"), State: query.Get("state"),
		CodeChallenge: query.Get("code_challenge"), CodeChallengeMethod: query.Get("code_challenge_method"), Query: query,
	}
	if req.RedirectURI == "" {
		s.mu.Lock()
		if client, ok := s.clients[req.ClientID]; ok && len(client.RedirectURIs) > 0 {
			req.RedirectURI = client.RedirectURIs[0]
		}
		s.mu.Unlock()
	}
	params, problem := s.authorize(req, true)
	if problem != "" {
		http.Error(w, problem, http.StatusNotFound)
		return
	}
	mockhttp.Redirect(w, r, req.RedirectURI, params)
}

// githubToken answers errors with HTTP 200 and an error field, and encodes the response as a form unless the client
// accepts JSON, as GitHub does.
func (s *Server) githubToken(w http.ResponseWriter, r *http.Request) {
	tok, grantType, oerr := s.exchange(r)
	fields := map[string]any{}
	if oerr != nil {
		code := oerr.code
		switch {
		case code == "invalid_client":
			code = "incorrect_client_credentials"
		case code == "invalid_grant" && grantType == grantRefreshToken:
			code = "bad_refresh_token"
		case code == "invalid_grant":
			code = "bad_verification_code"
		}
		fields["error"], fields["error_description"], fields["error_uri"] = code, oerr.description, githubDocsURL
	} else {
		fields["access_token"], fields["token_type"] = tok.access, "bearer"
		fields["scope"] = strings.Join(strings.Fields(tok.scope), ",")
		if tok.refresh != "" {
			fields["refresh_token"], fields["expires_in"] = tok.refresh, int64(s.config.TokenTTL/time.Second)
		}
	}
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		mockhttp.WriteJSON(w, http.StatusOK, fields)
		return
	}
	form := url.Values{}
	for key, value := range fields {
		form.Set(key, fmt.Sprint(value))
	}
	w.Header().Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	_, _ = w.Write([]byte(form.Encode()))
}

// githubCaller returns the token's user, nil for an anonymous request when anonymous is allowed, or writes a 401.
func (s *Server) githubCaller(w http.ResponseWriter, r *http.Request, anonymous bool) (*User, bool) {
	header := r.Header.Get("Authorization")
	value, ok := strings.CutPrefix(header, "Bearer ")
	if !ok {
		value, ok = strings.CutPrefix(header, "token ")
	}
	if !ok {
		if anonymous {
			return nil, true
		}
		githubError(w, http.StatusUnauthorized, "Requires authentication")
		return nil, false
	}
	user := s.authenticated(value)
	if user == nil {
		githubError(w, http.StatusUnauthorized, "Bad credentials")
		return nil, false
	}
	w.Header().Set("X-OAuth-Scopes", strings.Join(strings.Fields(s.scopeOf(value)), ", "))
	return user, true
}

func (s *Server) githubUser(w http.ResponseWriter, r *http.Request) {
	user, ok := s.githubCaller(w, r, false)
	if !ok {
		return
	}
	var email any
	if user.Email != "" {
		email = user.Email
	}
	mockhttp.WriteJSON(w, http.StatusOK, map[string]any{
		"login": user.Login, "id": user.ID, "type": "User", "name": user.Name, "email": email,
		"avatar_url": user.AvatarURL, "html_url": s.base + "/" + user.Login,
	})
}

func (s *Server) githubEmails(w http.ResponseWriter, r *http.Request) {
	user, ok := s.githubCaller(w, r, false)
	if !ok {
		return
	}
	emails := make([]map[string]any, 0, len(user.Emails))
	for _, email := range user.Emails {
		var visibility any
		if email.Primary {
			visibility = "private"
		}
		emails = append(emails, map[string]any{"email": email.Address, "primary": email.Primary, "verified": email.Verified, "visibility": visibility})
	}
	mockhttp.WriteJSON(w, http.StatusOK, emails)
}

func (s *Server) githubRepositories(w http.ResponseWriter, r *http.Request) {
	user, ok := s.githubCaller(w, r, false)
	if !ok {
		return
	}
	repos, p, err := paginate(r, s.repositories(user.Login, true), githubPerPage)
	if err != nil {
		githubError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	body := make([]map[string]any, 0, len(repos))
	for _, repo := range repos {
		body = append(body, s.githubRepositoryJSON(repo))
	}
	if link := s.linkHeader(r, p); link != "" {
		w.Header().Set("Link", link)
	}
	mockhttp.WriteJSON(w, http.StatusOK, body)
}

func (s *Server) githubRepository(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.githubReadable(w, r)
	if ok {
		mockhttp.WriteJSON(w, http.StatusOK, s.githubRepositoryJSON(repo))
	}
}

func (s *Server) githubBranches(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.githubReadable(w, r)
	if !ok {
		return
	}
	branches, p, err := paginate(r, repo.Branches, githubPerPage)
	if err != nil {
		githubError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	body := make([]map[string]any, 0, len(branches))
	for _, branch := range branches {
		body = append(body, map[string]any{
			"name":      branch.Name,
			"commit":    map[string]any{"sha": branch.SHA, "url": s.APIURL() + "/repos/" + repo.Owner + "/" + repo.Name + "/commits/" + branch.SHA},
			"protected": false,
		})
	}
	if link := s.linkHeader(r, p); link != "" {
		w.Header().Set("Link", link)
	}
	mockhttp.WriteJSON(w, http.StatusOK, body)
}

// githubReadable answers 404 for a repository the caller may not read, so private repositories stay hidden.
func (s *Server) githubReadable(w http.ResponseWriter, r *http.Request) (*Repository, bool) {
	user, ok := s.githubCaller(w, r, true)
	if !ok {
		return nil, false
	}
	login := ""
	if user != nil {
		login = user.Login
	}
	repo := s.repository(r.PathValue("owner"), r.PathValue("repo"), login)
	if repo == nil {
		githubError(w, http.StatusNotFound, "Not Found")
		return nil, false
	}
	return repo, true
}

func (s *Server) githubRepositoryJSON(repo *Repository) map[string]any {
	fullName := repo.Owner + "/" + repo.Name
	visibility, ownerType := "public", "Organization"
	if repo.Private {
		visibility = "private"
	}
	s.mu.Lock()
	if s.users[repo.Owner] != nil {
		ownerType = "User"
	}
	s.mu.Unlock()
	return map[string]any{
		"id": repo.ID, "name": repo.Name, "full_name": fullName, "private": repo.Private, "visibility": visibility,
		"owner":          map[string]any{"login": repo.Owner, "type": ownerType},
		"default_branch": repo.DefaultBranch,
		"html_url":       s.base + "/" + fullName,
		"clone_url":      s.base + "/" + fullName + ".git",
		"ssh_url":        "git@" + s.host + ":" + fullName + ".git",
		"url":            s.APIURL() + "/repos/" + fullName,
	}
}

func githubError(w http.ResponseWriter, status int, message string) {
	mockhttp.WriteJSON(w, status, map[string]string{"message": message, "documentation_url": githubDocsURL, "status": strconv.Itoa(status)})
}
