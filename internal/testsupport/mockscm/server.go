// Package mockscm is an in-process GitHub-like or GitLab-like SCM for tests: the OAuth web flow with token exchange and
// refresh, the current user and their emails, repository lookup and listing with pagination, and branches, with
// programmable users, repositories, and consent, and per-endpoint failure injection. Response shapes follow the GitHub
// REST API (enterprise layout, /api/v3) and the GitLab REST API v4.
package mockscm

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/testsupport/mockhttp"
)

type Flavor string

const (
	GitHub Flavor = "github"
	GitLab Flavor = "gitlab"
)

type Endpoint string

const (
	EndpointAuthorize    Endpoint = "authorize"
	EndpointToken        Endpoint = "token"
	EndpointUser         Endpoint = "user"
	EndpointUserEmails   Endpoint = "user_emails"
	EndpointRepository   Endpoint = "repository"
	EndpointRepositories Endpoint = "repositories"
	EndpointBranches     Endpoint = "branches"
)

const (
	defaultCodeTTL       = time.Minute
	gitlabTokenTTL       = 2 * time.Hour
	defaultBranch        = "main"
	maxPerPage           = 100
	commitSHABytes       = 20
	grantAuthorizationCd = "authorization_code"
	grantRefreshToken    = "refresh_token"
)

type Config struct {
	mockhttp.ServerConfig
	// TokenTTL, when positive, makes access tokens expire and come with a refresh token. Zero issues tokens that never
	// expire, as GitHub OAuth apps do; NewGitLab turns zero into GitLab's two hours.
	TokenTTL time.Duration
	// CodeTTL defaults to a minute.
	CodeTTL time.Duration
	// Clock defaults to time.Now.
	Clock func() time.Time
}

type OAuthClient struct {
	ID           string
	Secret       string
	RedirectURIs []string
}

type User struct {
	// ID is assigned by AddUser when zero.
	ID int64
	// Login is the GitHub login or the GitLab username.
	Login     string
	Name      string
	Email     string
	AvatarURL string
	Emails    []Email
}

type Email struct {
	Address  string
	Primary  bool
	Verified bool
}

type Repository struct {
	// ID is assigned by AddRepository when zero.
	ID int64
	// Owner is the GitHub owner login or the GitLab namespace path.
	Owner         string
	Name          string
	Private       bool
	DefaultBranch string
	// Branches default to the default branch; a branch without SHA gets a stable one.
	Branches []Branch
	// Members can read a private repository besides its owner; repository listings show the repositories a user owns
	// or is a member of.
	Members []string
}

type Branch struct {
	Name string
	SHA  string
}

type AuthorizationRequest struct {
	ClientID            string
	RedirectURI         string
	Scope               string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
	Query               url.Values
}

// Consent answers an authorization request: the user Login authorizes the client, unless Error (an RFC 6749
// §4.1.2.1 error code such as access_denied) is returned to the client instead.
type Consent struct {
	Login            string
	Error            string
	ErrorDescription string
}

type Server struct {
	flavor  Flavor
	config  Config
	base    string
	host    string
	server  *httptest.Server
	faults  *mockhttp.Faults
	mu      sync.Mutex
	nextID  int64
	clients map[string]OAuthClient
	users   map[string]*User
	repos   []*Repository
	consent func(AuthorizationRequest) Consent
	codes   map[string]*grant
	access  map[string]*token
	refresh map[string]*token
}

// NewGitHub starts a GitHub-like server until the test ends. The first user added authorizes OAuth requests until
// SetAuthorizingUser or SetConsent says otherwise.
func NewGitHub(t testing.TB, config Config) *Server {
	t.Helper()
	return start(t, GitHub, config)
}

// NewGitLab starts a GitLab-like server until the test ends; see NewGitHub.
func NewGitLab(t testing.TB, config Config) *Server {
	t.Helper()
	if config.TokenTTL == 0 {
		config.TokenTTL = gitlabTokenTTL
	}
	return start(t, GitLab, config)
}

func start(t testing.TB, flavor Flavor, config Config) *Server {
	t.Helper()
	if config.CodeTTL == 0 {
		config.CodeTTL = defaultCodeTTL
	}
	if config.Clock == nil {
		config.Clock = time.Now
	}
	s := &Server{
		flavor:  flavor,
		config:  config,
		faults:  mockhttp.NewFaults(),
		clients: map[string]OAuthClient{},
		users:   map[string]*User{},
		codes:   map[string]*grant{},
		access:  map[string]*token{},
		refresh: map[string]*token{},
	}
	mux := http.NewServeMux()
	handle := func(pattern string, endpoint Endpoint, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, s.faults.Wrap(string(endpoint), handler))
	}
	if flavor == GitHub {
		s.githubRoutes(handle)
	} else {
		s.gitlabRoutes(handle)
	}
	s.server, s.base = mockhttp.StartServer(t, mux, config.ServerConfig)
	base, err := url.Parse(s.base)
	if err != nil {
		t.Fatalf("mockscm: parse the base URL: %v", err)
	}
	s.host = base.Hostname()
	return s
}

// URL is the web base URL: the OAuth endpoints and the repositories' web and clone URLs.
func (s *Server) URL() string {
	return s.base
}

// APIURL is the REST API base URL without a trailing slash.
func (s *Server) APIURL() string {
	if s.flavor == GitHub {
		return s.base + githubAPIPrefix
	}
	return s.base + gitlabAPIPrefix
}

// HTTPClient trusts the server's certificate when it serves TLS.
func (s *Server) HTTPClient() *http.Client {
	return s.server.Client()
}

func (s *Server) RegisterClient(client OAuthClient) {
	s.mu.Lock()
	defer s.mu.Unlock()
	client.RedirectURIs = slices.Clone(client.RedirectURIs)
	s.clients[client.ID] = client
}

func (s *Server) AddUser(user User) User {
	s.mu.Lock()
	defer s.mu.Unlock()
	if user.ID == 0 {
		user.ID = s.newID()
	}
	user.Emails = slices.Clone(user.Emails)
	if s.consent == nil {
		login := user.Login
		s.consent = func(AuthorizationRequest) Consent { return Consent{Login: login} }
	}
	s.users[user.Login] = &user
	return user
}

func (s *Server) AddRepository(repo Repository) Repository {
	s.mu.Lock()
	defer s.mu.Unlock()
	if repo.ID == 0 {
		repo.ID = s.newID()
	}
	if repo.DefaultBranch == "" {
		repo.DefaultBranch = defaultBranch
	}
	if len(repo.Branches) == 0 {
		repo.Branches = []Branch{{Name: repo.DefaultBranch}}
	}
	repo.Branches = slices.Clone(repo.Branches)
	for i, branch := range repo.Branches {
		if branch.SHA == "" {
			sum := sha256.Sum256([]byte(repo.Owner + "/" + repo.Name + "@" + branch.Name))
			repo.Branches[i].SHA = hex.EncodeToString(sum[:commitSHABytes])
		}
	}
	repo.Members = slices.Clone(repo.Members)
	s.repos = append(s.repos, &repo)
	return repo
}

func (s *Server) newID() int64 {
	s.nextID++
	return s.nextID
}

// SetAuthorizingUser makes login authorize every OAuth request without asking.
func (s *Server) SetAuthorizingUser(login string) {
	s.SetConsent(func(AuthorizationRequest) Consent { return Consent{Login: login} })
}

func (s *Server) SetConsent(consent func(AuthorizationRequest) Consent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.consent = consent
}

// IssueToken returns an access token of login without the OAuth flow, like a personal access token.
func (s *Server) IssueToken(login, scope string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.issue(login, scope, "").access
}

// RevokeToken invalidates an access or refresh token and its pair, as when the user revokes the authorization.
func (s *Server) RevokeToken(value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tok := s.access[value]
	if tok == nil {
		tok = s.refresh[value]
	}
	if tok != nil {
		delete(s.access, tok.access)
		delete(s.refresh, tok.refresh)
	}
}

func (s *Server) InjectFault(endpoint Endpoint, fault mockhttp.Fault) {
	s.faults.Inject(string(endpoint), fault)
}

func (s *Server) ClearFaults() {
	s.faults.Clear()
}

func (s *Server) Requests(endpoint Endpoint) int {
	return s.faults.Requests(string(endpoint))
}
