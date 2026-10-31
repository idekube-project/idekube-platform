package mockscm

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/idekube-project/idekube-platform/internal/testsupport/mockhttp"
)

const (
	gitlabAPIPrefix = "/api/v4"
	gitlabPerPage   = 20
)

func (s *Server) gitlabRoutes(handle func(string, Endpoint, http.HandlerFunc)) {
	handle("GET /oauth/authorize", EndpointAuthorize, s.gitlabAuthorize)
	handle("POST /oauth/token", EndpointToken, s.gitlabToken)
	handle("GET "+gitlabAPIPrefix+"/user", EndpointUser, s.gitlabUser)
	handle("GET "+gitlabAPIPrefix+"/user/emails", EndpointUserEmails, s.gitlabEmails)
	handle("GET "+gitlabAPIPrefix+"/projects", EndpointRepositories, s.gitlabProjects)
	handle("GET "+gitlabAPIPrefix+"/projects/{id}", EndpointRepository, s.gitlabProject)
	handle("GET "+gitlabAPIPrefix+"/projects/{id}/repository/branches", EndpointBranches, s.gitlabBranches)
}

func (s *Server) gitlabAuthorize(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	req := AuthorizationRequest{
		ClientID: query.Get("client_id"), RedirectURI: query.Get("redirect_uri"), Scope: query.Get("scope"), State: query.Get("state"),
		CodeChallenge: query.Get("code_challenge"), CodeChallengeMethod: query.Get("code_challenge_method"), Query: query,
	}
	params, problem := s.authorize(req, query.Get("response_type") == "code")
	if problem != "" {
		http.Error(w, problem, http.StatusBadRequest)
		return
	}
	mockhttp.Redirect(w, r, req.RedirectURI, params)
}

func (s *Server) gitlabToken(w http.ResponseWriter, r *http.Request) {
	tok, _, oerr := s.exchange(r)
	if oerr != nil {
		mockhttp.WriteJSON(w, oerr.status, map[string]string{"error": oerr.code, "error_description": oerr.description})
		return
	}
	mockhttp.WriteJSON(w, http.StatusOK, map[string]any{
		"access_token":  tok.access,
		"token_type":    "Bearer",
		"expires_in":    int64(s.config.TokenTTL / time.Second),
		"refresh_token": tok.refresh,
		"scope":         tok.scope,
		"created_at":    s.config.Clock().Unix(),
	})
}

// gitlabCaller returns the token's user, nil for an anonymous request when anonymous is allowed, or writes a 401.
func (s *Server) gitlabCaller(w http.ResponseWriter, r *http.Request, anonymous bool) (*User, bool) {
	value, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		value = r.Header.Get("PRIVATE-TOKEN")
		ok = value != ""
	}
	if !ok && anonymous {
		return nil, true
	}
	user := s.authenticated(value)
	if user == nil {
		gitlabError(w, http.StatusUnauthorized, "401 Unauthorized")
		return nil, false
	}
	return user, true
}

func (s *Server) gitlabUser(w http.ResponseWriter, r *http.Request) {
	user, ok := s.gitlabCaller(w, r, false)
	if !ok {
		return
	}
	mockhttp.WriteJSON(w, http.StatusOK, map[string]any{
		"id": user.ID, "username": user.Login, "name": user.Name, "state": "active", "email": user.Email,
		"avatar_url": user.AvatarURL, "web_url": s.base + "/" + user.Login,
	})
}

func (s *Server) gitlabEmails(w http.ResponseWriter, r *http.Request) {
	user, ok := s.gitlabCaller(w, r, false)
	if !ok {
		return
	}
	confirmedAt := s.config.Clock().UTC().Format(time.RFC3339)
	emails := make([]map[string]any, 0, len(user.Emails))
	for i, email := range user.Emails {
		var confirmed any
		if email.Verified {
			confirmed = confirmedAt
		}
		emails = append(emails, map[string]any{"id": i + 1, "email": email.Address, "confirmed_at": confirmed})
	}
	mockhttp.WriteJSON(w, http.StatusOK, emails)
}

// gitlabProjects lists every project the caller may read, or with membership=true only those they belong to.
func (s *Server) gitlabProjects(w http.ResponseWriter, r *http.Request) {
	user, ok := s.gitlabCaller(w, r, true)
	if !ok {
		return
	}
	login := ""
	if user != nil {
		login = user.Login
	}
	all := s.repositories(login, r.URL.Query().Get("membership") == "true")
	projects, p, err := paginate(r, all, gitlabPerPage)
	if err != nil {
		gitlabError(w, http.StatusBadRequest, "400 Bad request - "+err.Error())
		return
	}
	body := make([]map[string]any, 0, len(projects))
	for _, project := range projects {
		body = append(body, s.gitlabProjectJSON(project))
	}
	s.gitlabPageHeaders(w, r, p, len(all))
	mockhttp.WriteJSON(w, http.StatusOK, body)
}

func (s *Server) gitlabProject(w http.ResponseWriter, r *http.Request) {
	project, ok := s.gitlabReadable(w, r)
	if ok {
		mockhttp.WriteJSON(w, http.StatusOK, s.gitlabProjectJSON(project))
	}
}

func (s *Server) gitlabBranches(w http.ResponseWriter, r *http.Request) {
	project, ok := s.gitlabReadable(w, r)
	if !ok {
		return
	}
	branches, p, err := paginate(r, project.Branches, gitlabPerPage)
	if err != nil {
		gitlabError(w, http.StatusBadRequest, "400 Bad request - "+err.Error())
		return
	}
	body := make([]map[string]any, 0, len(branches))
	for _, branch := range branches {
		body = append(body, map[string]any{
			"name": branch.Name, "default": branch.Name == project.DefaultBranch, "protected": false,
			"commit": map[string]any{"id": branch.SHA},
		})
	}
	s.gitlabPageHeaders(w, r, p, len(project.Branches))
	mockhttp.WriteJSON(w, http.StatusOK, body)
}

// gitlabReadable resolves a numeric project ID or a URL-encoded path; projects the caller may not read are not found.
func (s *Server) gitlabReadable(w http.ResponseWriter, r *http.Request) (*Repository, bool) {
	user, ok := s.gitlabCaller(w, r, true)
	if !ok {
		return nil, false
	}
	login := ""
	if user != nil {
		login = user.Login
	}
	id := r.PathValue("id")
	var project *Repository
	if numeric, err := strconv.ParseInt(id, 10, 64); err == nil {
		project = s.repositoryByID(numeric, login)
	} else if slash := strings.LastIndex(id, "/"); slash > 0 {
		project = s.repository(id[:slash], id[slash+1:], login)
	}
	if project == nil {
		gitlabError(w, http.StatusNotFound, "404 Project Not Found")
		return nil, false
	}
	return project, true
}

func (s *Server) gitlabProjectJSON(project *Repository) map[string]any {
	fullPath := project.Owner + "/" + project.Name
	visibility, kind := "public", "group"
	if project.Private {
		visibility = "private"
	}
	s.mu.Lock()
	if s.users[project.Owner] != nil {
		kind = "user"
	}
	s.mu.Unlock()
	return map[string]any{
		"id": project.ID, "name": project.Name, "path": project.Name, "path_with_namespace": fullPath,
		"name_with_namespace": strings.ReplaceAll(project.Owner, "/", " / ") + " / " + project.Name,
		"default_branch":      project.DefaultBranch, "visibility": visibility,
		"namespace":        map[string]any{"full_path": project.Owner, "path": project.Owner[strings.LastIndex(project.Owner, "/")+1:], "kind": kind},
		"web_url":          s.base + "/" + fullPath,
		"http_url_to_repo": s.base + "/" + fullPath + ".git",
		"ssh_url_to_repo":  "git@" + s.host + ":" + fullPath + ".git",
	}
}

func (s *Server) gitlabPageHeaders(w http.ResponseWriter, r *http.Request, p page, total int) {
	header := w.Header()
	header.Set("X-Page", strconv.Itoa(p.number))
	header.Set("X-Per-Page", strconv.Itoa(p.perPage))
	header.Set("X-Total", strconv.Itoa(total))
	header.Set("X-Total-Pages", strconv.Itoa(p.last))
	header.Set("X-Next-Page", "")
	header.Set("X-Prev-Page", "")
	if p.number < p.last {
		header.Set("X-Next-Page", strconv.Itoa(p.number+1))
	}
	if p.number > 1 {
		header.Set("X-Prev-Page", strconv.Itoa(p.number-1))
	}
	if link := s.linkHeader(r, p); link != "" {
		header.Set("Link", link)
	}
}

func gitlabError(w http.ResponseWriter, status int, message string) {
	mockhttp.WriteJSON(w, status, map[string]string{"message": message})
}
