package git

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

// Provider is a Git host people connect their account on through OAuth.
type Provider struct {
	Name         string          `json:"name" pattern:"^[a-z0-9][a-z0-9-]*$" maxLength:"64" patternDescription:"lower-case letters, digits and dashes, starting with a letter or digit"`
	Kind         string          `json:"kind" enum:"github,gitlab,gitea"`
	Title        string          `json:"title" doc:"Shown to people; the name when empty."`
	BaseURL      string          `json:"base_url" doc:"Where the host is served, e.g. https://github.com or https://gitlab.example.org."`
	ClientID     string          `json:"client_id"`
	ClientSecret settings.Secret `json:"client_secret"`
}

type Settings struct {
	Providers         []Provider `json:"providers" doc:"The OAuth applications registered on Git hosts, with <external_url>/v1/git/callback as their callback."`
	AllowInsecureHTTP bool       `json:"allow_insecure_http" advanced:"true" doc:"Allow plain http:// Git hosts and repository URLs. Leave off outside isolated development environments."`
}

func (s Settings) Validate() error {
	seen := map[string]bool{}
	for _, p := range s.Providers {
		if seen[p.Name] {
			return fmt.Errorf("providers: %s is named twice", p.Name)
		}
		seen[p.Name] = true
		if _, err := hostOf(p.BaseURL, s.AllowInsecureHTTP); err != nil {
			return fmt.Errorf("providers: %s: %w", p.Name, err)
		}
	}
	return nil
}

var Section = settings.New("git", "Git", func() Settings { return Settings{Providers: []Provider{}} })

func (g *Git) provider(name string) (Provider, bool) {
	for _, p := range Section.Of(g.d.Settings).Providers {
		if p.Name == name {
			return p, true
		}
	}
	return Provider{}, false
}

var (
	errURLUserinfo   = errors.New("URL must not contain credentials (user:password@)")
	errInsecureURL   = errors.New("plain http:// URLs are not allowed; use https://")
	errInvalidURL    = errors.New("not a valid https:// Git URL")
	errEmptyRepoPath = errors.New("repository URL must include a repository path")
)

func normalizeHost(scheme, host string) string {
	host = strings.ToLower(host)
	switch scheme {
	case "https":
		return strings.TrimSuffix(host, ":443")
	case "http":
		return strings.TrimSuffix(host, ":80")
	}
	return host
}

func parseGitURL(raw string, allowHTTP bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n") {
		return nil, errInvalidURL
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return nil, errInvalidURL
	}
	if u.User != nil {
		return nil, errURLUserinfo
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
	case "http":
		if !allowHTTP {
			return nil, errInsecureURL
		}
	default:
		return nil, errInvalidURL
	}
	u.Scheme = scheme
	u.Host = normalizeHost(scheme, u.Host)
	return u, nil
}

// hostOf is what git matches credentials against: scheme://host[:port].
func hostOf(raw string, allowHTTP bool) (string, error) {
	u, err := parseGitURL(raw, allowHTTP)
	if err != nil {
		return "", err
	}
	return u.Scheme + "://" + u.Host, nil
}

func normalizeRepoPath(rawPath string) string {
	p := strings.Trim(strings.TrimSpace(rawPath), "/")
	return strings.TrimSuffix(p, ".git")
}

// repoCoord extracts the normalized (protocol, host, repoPath) tuple used to
// scope credentials strictly to an attached repository.
func repoCoord(raw string, allowHTTP bool) (protocol, host, repoPath string, err error) {
	u, err := parseGitURL(raw, allowHTTP)
	if err != nil {
		return "", "", "", err
	}
	repoPath = normalizeRepoPath(u.Path)
	if repoPath == "" {
		return "", "", "", errEmptyRepoPath
	}
	return u.Scheme, u.Host, repoPath, nil
}

func validateCloneURL(raw string, allowHTTP bool) error {
	_, _, _, err := repoCoord(raw, allowHTTP)
	return err
}

func urlAPIError(field string, err error) error {
	switch {
	case errors.Is(err, errURLUserinfo):
		return apierr.New(http.StatusUnprocessableEntity, "git_url_userinfo", "%s: %v", field, err)
	case errors.Is(err, errInsecureURL):
		return apierr.New(http.StatusUnprocessableEntity, "git_insecure_url", "%s: %v", field, err)
	default:
		return apierr.Invalid("%s: %v", field, err)
	}
}

// forge is how one kind of Git host does OAuth and answers its API.
type forge struct {
	authorize, token string
	scopes           []string
	// Read-only OAuth scopes, when the forge supports them without write access.
	roScopes []string
	api      func(base string) string
	// The field of the signed-in user that holds their login.
	login string
	// Who git presents an OAuth token as.
	username func(login string) string
	repos    func(api, q string) string
	decode   func(raw []byte) ([]Repository, error)
}

var forges = map[string]forge{
	"github": {
		authorize: "/login/oauth/authorize", token: "/login/oauth/access_token",
		scopes: []string{"repo", "read:user", "user:email"},
		api: func(base string) string {
			if base == "https://github.com" {
				return "https://api.github.com"
			}
			return base + "/api/v3"
		},
		login: "login", username: func(login string) string { return login },
		repos: func(api, _ string) string {
			return api + "/user/repos?per_page=100&sort=updated&affiliation=owner,collaborator,organization_member"
		},
		decode: decodeAs[hubRepo],
	},
	"gitlab": {
		authorize: "/oauth/authorize", token: "/oauth/token",
		scopes:   []string{"read_user", "read_api", "read_repository", "write_repository"},
		roScopes: []string{"read_user", "read_api", "read_repository"},
		api:      func(base string) string { return base + "/api/v4" },
		login:    "username", username: func(string) string { return "oauth2" },
		repos: func(api, q string) string {
			return api + "/projects?membership=true&simple=true&order_by=last_activity_at&per_page=50&search=" + url.QueryEscape(q)
		},
		decode: decodeAs[labProject],
	},
	"gitea": {
		authorize: "/login/oauth/authorize", token: "/login/oauth/access_token",
		scopes:   []string{"write:repository", "read:user"},
		roScopes: []string{"read:repository", "read:user"},
		api:      func(base string) string { return base + "/api/v1" },
		login:    "login", username: func(login string) string { return login },
		repos:  func(api, _ string) string { return api + "/user/repos?limit=50" },
		decode: decodeAs[hubRepo],
	},
}

// hubRepo is a repository as GitHub and Gitea list it.
type hubRepo struct {
	FullName      string `json:"full_name"`
	CloneURL      string `json:"clone_url"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
}

func (r hubRepo) repository() Repository {
	return Repository{Name: r.FullName, URL: r.CloneURL, Ref: r.DefaultBranch, Private: r.Private}
}

// labProject is a repository as GitLab lists it.
type labProject struct {
	Path          string `json:"path_with_namespace"`
	CloneURL      string `json:"http_url_to_repo"`
	DefaultBranch string `json:"default_branch"`
	Visibility    string `json:"visibility"`
}

func (r labProject) repository() Repository {
	return Repository{Name: r.Path, URL: r.CloneURL, Ref: r.DefaultBranch, Private: r.Visibility != "public"}
}

func decodeAs[T interface{ repository() Repository }](raw []byte) ([]Repository, error) {
	var items []T
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	out := make([]Repository, len(items))
	for i, item := range items {
		out[i] = item.repository()
	}
	return out, nil
}

// oauth is the OAuth client of a provider using its default read-write scopes.
func oauth(p Provider, callback string) *oauth2.Config {
	return oauthForScope(p, callback, ModeRW)
}

// oauthForScope returns the OAuth client configured for the requested scope
// ("rw" or "ro").
func oauthForScope(p Provider, callback, scope string) *oauth2.Config {
	f := forges[p.Kind]
	scopes := f.scopes
	if scope == ModeRO && len(f.roScopes) > 0 {
		scopes = f.roScopes
	}
	base := strings.TrimRight(p.BaseURL, "/")
	return &oauth2.Config{
		ClientID: p.ClientID, ClientSecret: string(p.ClientSecret), RedirectURL: callback, Scopes: scopes,
		Endpoint: oauth2.Endpoint{AuthURL: base + f.authorize, TokenURL: base + f.token},
	}
}

// revokeToken revokes an OAuth account's upstream tokens when supported by the
// provider. It must be called outside any database transaction.
func revokeToken(ctx context.Context, p Provider, accessToken, refreshToken string) (revoked bool, note string, err error) {
	base := strings.TrimRight(p.BaseURL, "/")
	switch p.Kind {
	case "github":
		apiBase := forges["github"].api(base)
		endpoint := apiBase + "/applications/" + url.PathEscape(p.ClientID) + "/grant"
		payload, err := json.Marshal(map[string]string{"access_token": accessToken})
		if err != nil {
			return false, "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, bytes.NewReader(payload))
		if err != nil {
			return false, "", err
		}
		req.SetBasicAuth(p.ClientID, string(p.ClientSecret))
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return false, "", err
		}
		defer func() { _ = resp.Body.Close() }()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotFound {
			return true, "", nil
		}
		return false, "", fmt.Errorf("github grant revocation answered %s", resp.Status)

	case "gitlab":
		post := func(tok, hint string) error {
			form := url.Values{
				"client_id":       {p.ClientID},
				"client_secret":   {string(p.ClientSecret)},
				"token":           {tok},
				"token_type_hint": {hint},
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/oauth/revoke", strings.NewReader(form.Encode()))
			if err != nil {
				return err
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Accept", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				return err
			}
			defer func() { _ = resp.Body.Close() }()
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("gitlab %s revocation answered %s", hint, resp.Status)
			}
			return nil
		}
		if refreshToken != "" {
			if err := post(refreshToken, "refresh_token"); err != nil {
				return false, "", err
			}
		}
		if accessToken != "" {
			if err := post(accessToken, "access_token"); err != nil {
				return false, "", err
			}
		}
		return true, "", nil

	case "gitea":
		return false, "gitea_no_revoke", nil

	default:
		return false, "provider_removed", nil
	}
}

var client = &http.Client{
	Timeout: 15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// ask calls a provider's API with a token and reads its answer.
func ask(ctx context.Context, address, token string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", address, response.Status)
	}
	return raw, nil
}

// profile is who a token stands for on its provider, including optional commit
// author metadata when the provider exposes it.
type profile struct {
	Login string
	Name  string
	Email string
}

type githubEmail struct {
	Email    string `json:"email"`
	Primary  bool   `json:"primary"`
	Verified bool   `json:"verified"`
}

func cleanHeaderField(s string, maxLen int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == 0 {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if runed := []rune(s); len(runed) > maxLen {
		return string(runed[:maxLen])
	}
	return s
}

// identity resolves who a token stands for on its provider, along with their
// display name and primary email for git commits when available.
func identity(ctx context.Context, p Provider, token string) (profile, error) {
	f := forges[p.Kind]
	apiBase := f.api(strings.TrimRight(p.BaseURL, "/"))
	raw, err := ask(ctx, apiBase+"/user", token)
	if err != nil {
		return profile{}, err
	}
	var user map[string]any
	if err := json.Unmarshal(raw, &user); err != nil {
		return profile{}, err
	}
	who, _ := user[f.login].(string)
	if who == "" {
		return profile{}, errors.New("the provider did not say who signed in")
	}
	name, _ := user["name"].(string)
	if name == "" {
		name, _ = user["full_name"].(string)
	}
	email, _ := user["email"].(string)
	if email == "" && p.Kind == "github" {
		if rawEmails, err := ask(ctx, apiBase+"/user/emails", token); err == nil {
			var list []githubEmail
			if json.Unmarshal(rawEmails, &list) == nil {
				for _, e := range list {
					if e.Primary && e.Verified && e.Email != "" {
						email = e.Email
						break
					}
					if email == "" && e.Verified && e.Email != "" {
						email = e.Email
					}
				}
			}
		}
	}
	return profile{
		Login: who,
		Name:  cleanHeaderField(name, 128),
		Email: cleanHeaderField(email, 254),
	}, nil
}

// Repository is a repository someone may clone, as their provider lists it.
type Repository struct {
	Name    string `json:"name" doc:"e.g. owner/project."`
	URL     string `json:"url"`
	Ref     string `json:"ref" doc:"Its default branch."`
	Private bool   `json:"private"`
}

// repositories lists what an account may clone, most recently changed first.
func repositories(ctx context.Context, p Provider, token, q string) ([]Repository, error) {
	f := forges[p.Kind]
	raw, err := ask(ctx, f.repos(f.api(strings.TrimRight(p.BaseURL, "/")), q), token)
	if err != nil {
		return nil, err
	}
	all, err := f.decode(raw)
	if err != nil {
		return nil, err
	}
	var found []Repository
	for _, r := range all {
		if strings.Contains(strings.ToLower(r.Name), strings.ToLower(q)) {
			found = append(found, r)
		}
		if len(found) == 50 {
			break
		}
	}
	return found, nil
}
