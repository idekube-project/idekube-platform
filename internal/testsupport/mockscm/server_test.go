package mockscm_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/testsupport/mockhttp"
	"github.com/idekube-project/idekube-platform/internal/testsupport/mockscm"
)

const (
	clientID    = "platform"
	secret      = "client-secret"
	redirectURI = "https://console.example.test/scm/callback/conn-1"
)

var nextLinkPattern = regexp.MustCompile(`<([^>]+)>; rel="next"`)

type flavor struct {
	name string
	// org owns the shared repositories: a GitHub organization, or a nested GitLab group.
	org          string
	start        func(testing.TB, mockscm.Config) *mockscm.Server
	authorize    string
	token        string
	repository   func(owner, name string) string
	listing      string
	branches     func(owner, name string) string
	loginField   string
	cloneField   string
	notFound     string
	unauthorized string
}

func flavors() []flavor {
	return []flavor{
		{
			name: "github", org: "acme", start: mockscm.NewGitHub, authorize: "/login/oauth/authorize", token: "/login/oauth/access_token",
			repository: func(owner, name string) string { return "/repos/" + owner + "/" + name },
			listing:    "/user/repos",
			branches:   func(owner, name string) string { return "/repos/" + owner + "/" + name + "/branches" },
			loginField: "login", cloneField: "clone_url", notFound: "Not Found", unauthorized: "Bad credentials",
		},
		{
			name: "gitlab", org: "acme/platform", start: mockscm.NewGitLab, authorize: "/oauth/authorize", token: "/oauth/token",
			repository: func(owner, name string) string { return "/projects/" + url.PathEscape(owner+"/"+name) },
			listing:    "/projects?membership=true",
			branches: func(owner, name string) string {
				return "/projects/" + url.PathEscape(owner+"/"+name) + "/repository/branches"
			},
			loginField: "username", cloneField: "http_url_to_repo", notFound: "404 Project Not Found", unauthorized: "401 Unauthorized",
		},
	}
}

type env struct {
	t   *testing.T
	f   flavor
	scm *mockscm.Server
}

func newEnv(t *testing.T, f flavor, config mockscm.Config) *env {
	t.Helper()
	scm := f.start(t, config)
	scm.RegisterClient(mockscm.OAuthClient{ID: clientID, Secret: secret, RedirectURIs: []string{redirectURI}})
	scm.AddUser(mockscm.User{
		Login: "alice", Name: "Alice", Email: "alice@example.test",
		Emails: []mockscm.Email{{Address: "alice@example.test", Primary: true, Verified: true}, {Address: "alice@old.example.test"}},
	})
	scm.AddUser(mockscm.User{Login: "bob", Name: "Bob"})
	return &env{t: t, f: f, scm: scm}
}

// api sends GET path (relative to the API URL) with token, decodes the JSON body into out, and returns the response.
func (e *env) api(path, token string, out any) *http.Response {
	e.t.Helper()
	req, err := http.NewRequest(http.MethodGet, e.scm.APIURL()+path, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return e.do(req, out)
}

func (e *env) do(req *http.Request, out any) *http.Response {
	e.t.Helper()
	resp, err := e.scm.HTTPClient().Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			e.t.Fatalf("%s %s: decode: %v", req.Method, req.URL, err)
		}
	}
	return resp
}

// authorize runs the authorization request and returns the query of the redirect back to the client.
func (e *env) authorize(params url.Values) url.Values {
	e.t.Helper()
	params.Set("client_id", clientID)
	params.Set("redirect_uri", redirectURI)
	params.Set("response_type", "code")
	client := e.scm.HTTPClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Get(e.scm.URL() + e.f.authorize + "?" + params.Encode())
	if err != nil {
		e.t.Fatal(err)
	}
	_ = resp.Body.Close()
	location, err := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusFound || err != nil || !strings.HasPrefix(location.String(), redirectURI) {
		e.t.Fatalf("authorize: HTTP %d Location %q, want a redirect to %s", resp.StatusCode, resp.Header.Get("Location"), redirectURI)
	}
	return location.Query()
}

func (e *env) tokenRequest(params url.Values, out any) *http.Response {
	e.t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.scm.URL()+e.f.token, strings.NewReader(params.Encode()))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	return e.do(req, out)
}

// login runs the OAuth web flow with PKCE and returns the token response.
func (e *env) login(scope string) map[string]any {
	e.t.Helper()
	verifier := mockhttp.NewPKCEVerifier()
	query := e.authorize(url.Values{"scope": {scope}, "state": {"s1"}, "code_challenge": {mockhttp.PKCEChallenge(verifier)}, "code_challenge_method": {"S256"}})
	if query.Get("state") != "s1" || query.Get("code") == "" {
		e.t.Fatalf("authorization response %v lacks the code or the state", query)
	}
	var body map[string]any
	e.tokenRequest(url.Values{
		"grant_type": {"authorization_code"}, "code": {query.Get("code")}, "redirect_uri": {redirectURI},
		"client_id": {clientID}, "client_secret": {secret}, "code_verifier": {verifier},
	}, &body)
	if body["access_token"] == nil {
		e.t.Fatalf("token response = %v", body)
	}
	return body
}

// tokenError is the error code of a failed token request: GitHub answers 200 with an error field, GitLab a 4xx.
func (e *env) tokenError(params url.Values) string {
	e.t.Helper()
	var body map[string]any
	resp := e.tokenRequest(params, &body)
	if (e.f.name == "github") != (resp.StatusCode == http.StatusOK) {
		e.t.Errorf("failed token request: HTTP %d", resp.StatusCode)
	}
	code, _ := body["error"].(string)
	return code
}

func TestOAuthWebFlow(t *testing.T) {
	for _, f := range flavors() {
		t.Run(f.name, func(t *testing.T) {
			e := newEnv(t, f, mockscm.Config{})
			body := e.login("repo read_user")
			var user map[string]any
			if resp := e.api("/user", body["access_token"].(string), &user); resp.StatusCode != http.StatusOK || user[f.loginField] != "alice" {
				t.Fatalf("GET /user: HTTP %d %v", resp.StatusCode, user)
			}

			verifier := mockhttp.NewPKCEVerifier()
			code := e.authorize(url.Values{"code_challenge": {mockhttp.PKCEChallenge(verifier)}, "code_challenge_method": {"S256"}}).Get("code")
			exchange := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirectURI}, "client_id": {clientID}, "client_secret": {secret}}
			wantGrant := map[string]string{"github": "bad_verification_code", "gitlab": "invalid_grant"}[f.name]
			wantClient := map[string]string{"github": "incorrect_client_credentials", "gitlab": "invalid_client"}[f.name]
			exchange.Set("code_verifier", mockhttp.NewPKCEVerifier())
			if got := e.tokenError(exchange); got != wantGrant {
				t.Errorf("wrong code_verifier: error %q, want %q", got, wantGrant)
			}
			exchange.Set("code_verifier", verifier)
			if got := e.tokenError(exchange); got != wantGrant {
				t.Errorf("reused code: error %q, want %q", got, wantGrant)
			}
			exchange.Set("client_secret", "wrong")
			if got := e.tokenError(exchange); got != wantClient {
				t.Errorf("wrong client secret: error %q, want %q", got, wantClient)
			}

			e.scm.SetConsent(func(req mockscm.AuthorizationRequest) mockscm.Consent {
				return mockscm.Consent{Error: "access_denied", ErrorDescription: "denied " + req.Scope}
			})
			if query := e.authorize(url.Values{"scope": {"repo"}, "state": {"s2"}}); query.Get("error") != "access_denied" || query.Get("state") != "s2" {
				t.Errorf("denied authorization response = %v", query)
			}
		})
	}
}

func TestGitHubTokenWireFormat(t *testing.T) {
	e := newEnv(t, flavors()[0], mockscm.Config{})
	code := e.authorize(url.Values{"scope": {"repo user:email"}}).Get("code")
	req, _ := http.NewRequest(http.MethodPost, e.scm.URL()+"/login/oauth/access_token",
		strings.NewReader(url.Values{"code": {code}, "client_id": {clientID}, "client_secret": {secret}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := e.scm.HTTPClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	form, err := url.ParseQuery(string(raw))
	if err != nil || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		t.Fatalf("token response %q (%s): %v", raw, resp.Header.Get("Content-Type"), err)
	}
	if form.Get("token_type") != "bearer" || form.Get("scope") != "repo,user:email" || form.Get("access_token") == "" || form.Has("refresh_token") {
		t.Errorf("token response = %v", form)
	}
	var user map[string]any
	if resp := e.api("/user", form.Get("access_token"), &user); resp.Header.Get("X-OAuth-Scopes") != "repo, user:email" {
		t.Errorf("X-OAuth-Scopes = %q", resp.Header.Get("X-OAuth-Scopes"))
	}
}

func TestRefreshAndExpiry(t *testing.T) {
	for _, f := range flavors() {
		t.Run(f.name, func(t *testing.T) {
			var mu sync.Mutex
			now := time.Now()
			clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
			e := newEnv(t, f, mockscm.Config{TokenTTL: time.Hour, Clock: clock})
			body := e.login("api")
			if expiresIn, _ := body["expires_in"].(float64); expiresIn <= 0 || body["refresh_token"] == "" {
				t.Fatalf("expiring token response = %v", body)
			}
			refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {body["refresh_token"].(string)}, "client_id": {clientID}, "client_secret": {secret}}
			var refreshed map[string]any
			e.tokenRequest(refresh, &refreshed)
			if refreshed["access_token"] == nil || refreshed["refresh_token"] == body["refresh_token"] {
				t.Fatalf("refresh response = %v, want a new token pair", refreshed)
			}
			wantRefresh := map[string]string{"github": "bad_refresh_token", "gitlab": "invalid_grant"}[f.name]
			if got := e.tokenError(refresh); got != wantRefresh {
				t.Errorf("reused refresh token: error %q, want %q", got, wantRefresh)
			}
			if resp := e.api("/user", body["access_token"].(string), nil); resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("replaced access token: HTTP %d, want 401", resp.StatusCode)
			}
			access := refreshed["access_token"].(string)
			if resp := e.api("/user", access, nil); resp.StatusCode != http.StatusOK {
				t.Errorf("refreshed access token: HTTP %d, want 200", resp.StatusCode)
			}
			mu.Lock()
			now = now.Add(time.Hour)
			mu.Unlock()
			var problem map[string]any
			if resp := e.api("/user", access, &problem); resp.StatusCode != http.StatusUnauthorized || problem["message"] != f.unauthorized {
				t.Errorf("expired access token: HTTP %d %v", resp.StatusCode, problem)
			}
		})
	}
}

func TestRepositories(t *testing.T) {
	for _, f := range flavors() {
		t.Run(f.name, func(t *testing.T) {
			e := newEnv(t, f, mockscm.Config{})
			public := e.scm.AddRepository(mockscm.Repository{Owner: f.org, Name: "api", DefaultBranch: "trunk",
				Branches: []mockscm.Branch{{Name: "trunk"}, {Name: "feature", SHA: strings.Repeat("ab", 20)}}})
			e.scm.AddRepository(mockscm.Repository{Owner: f.org, Name: "secret", Private: true, Members: []string{"alice"}})
			for i := range 3 {
				e.scm.AddRepository(mockscm.Repository{Owner: "alice", Name: "r" + string(rune('a'+i)), Private: i%2 == 0})
			}
			alice, bob := e.scm.IssueToken("alice", "repo"), e.scm.IssueToken("bob", "repo")

			var repo map[string]any
			if resp := e.api(f.repository(f.org, "api"), "", &repo); resp.StatusCode != http.StatusOK {
				t.Fatalf("anonymous lookup of a public repository: HTTP %d", resp.StatusCode)
			}
			if repo["default_branch"] != "trunk" || repo["id"] != float64(public.ID) || repo[f.cloneField] != e.scm.URL()+"/"+f.org+"/api.git" {
				t.Errorf("repository = %v", repo)
			}
			for _, tc := range []struct {
				token string
				want  int
			}{{"", http.StatusNotFound}, {bob, http.StatusNotFound}, {alice, http.StatusOK}} {
				var body map[string]any
				if resp := e.api(f.repository(f.org, "secret"), tc.token, &body); resp.StatusCode != tc.want {
					t.Errorf("private repository with token %q: HTTP %d, want %d", tc.token, resp.StatusCode, tc.want)
				} else if tc.want == http.StatusNotFound && body["message"] != f.notFound {
					t.Errorf("not found body = %v", body)
				}
			}

			var names []string
			next := e.scm.APIURL() + f.listing + map[bool]string{true: "&", false: "?"}[strings.Contains(f.listing, "?")] + "per_page=2"
			for pages := 0; next != ""; pages++ {
				if pages > 3 {
					t.Fatal("listing does not end")
				}
				req, _ := http.NewRequest(http.MethodGet, next, nil)
				req.Header.Set("Authorization", "Bearer "+alice)
				var items []map[string]any
				resp := e.do(req, &items)
				for _, item := range items {
					names = append(names, item[map[string]string{"github": "full_name", "gitlab": "path_with_namespace"}[f.name]].(string))
				}
				next = ""
				if match := nextLinkPattern.FindStringSubmatch(resp.Header.Get("Link")); match != nil {
					next = match[1]
				}
				if f.name == "gitlab" && (resp.Header.Get("X-Total") != "4" || resp.Header.Get("X-Total-Pages") != "2") {
					t.Errorf("GitLab pagination headers = %v", resp.Header)
				}
			}
			if want := f.org + "/secret alice/ra alice/rb alice/rc"; strings.Join(names, " ") != want {
				t.Errorf("alice's repositories = %v, want %s", names, want)
			}

			var branches []map[string]any
			e.api(f.branches(f.org, "api"), "", &branches)
			if len(branches) != 2 || branches[0]["name"] != "trunk" {
				t.Fatalf("branches = %v", branches)
			}
			sha := branches[1]["commit"].(map[string]any)[map[string]string{"github": "sha", "gitlab": "id"}[f.name]]
			if sha != strings.Repeat("ab", 20) {
				t.Errorf("feature branch commit = %v", sha)
			}
		})
	}
}

func TestGitLabProjectByID(t *testing.T) {
	e := newEnv(t, flavors()[1], mockscm.Config{})
	project := e.scm.AddRepository(mockscm.Repository{Owner: "group/sub", Name: "proj"})
	var body map[string]any
	if resp := e.api("/projects/"+strconv.FormatInt(project.ID, 10), "", &body); resp.StatusCode != http.StatusOK || body["path_with_namespace"] != "group/sub/proj" {
		t.Errorf("project by ID: HTTP %d %v", resp.StatusCode, body)
	}
	if namespace := body["namespace"].(map[string]any); namespace["full_path"] != "group/sub" || namespace["path"] != "sub" {
		t.Errorf("namespace = %v", namespace)
	}
}

func TestUserEmails(t *testing.T) {
	for _, f := range flavors() {
		t.Run(f.name, func(t *testing.T) {
			e := newEnv(t, f, mockscm.Config{})
			var emails []map[string]any
			e.api("/user/emails", e.scm.IssueToken("alice", "user:email"), &emails)
			if len(emails) != 2 || emails[0]["email"] != "alice@example.test" {
				t.Fatalf("emails = %v", emails)
			}
			verified := map[string]func(map[string]any) bool{
				"github": func(m map[string]any) bool { return m["verified"] == true },
				"gitlab": func(m map[string]any) bool { return m["confirmed_at"] != nil },
			}[f.name]
			if !verified(emails[0]) || verified(emails[1]) {
				t.Errorf("verification state of %v, want only the first verified", emails)
			}
		})
	}
}

func TestFaultsAndRevocation(t *testing.T) {
	for _, f := range flavors() {
		t.Run(f.name, func(t *testing.T) {
			e := newEnv(t, f, mockscm.Config{})
			token := e.scm.IssueToken("alice", "repo")
			e.scm.InjectFault(mockscm.EndpointUser, mockhttp.Fault{Status: http.StatusForbidden, Header: http.Header{"Retry-After": {"60"}}, Body: `{"message":"rate limited"}`, Times: 1})
			if resp := e.api("/user", token, nil); resp.StatusCode != http.StatusForbidden || resp.Header.Get("Retry-After") != "60" {
				t.Errorf("injected fault: HTTP %d", resp.StatusCode)
			}
			if resp := e.api("/user", token, nil); resp.StatusCode != http.StatusOK {
				t.Errorf("after the fault: HTTP %d", resp.StatusCode)
			}
			e.scm.RevokeToken(token)
			if resp := e.api("/user", token, nil); resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("revoked token: HTTP %d, want 401", resp.StatusCode)
			}
			if n := e.scm.Requests(mockscm.EndpointUser); n != 3 {
				t.Errorf("user endpoint requests = %d, want 3", n)
			}
		})
	}
}
