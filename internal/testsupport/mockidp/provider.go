// Package mockidp is an in-process OpenID Connect provider for tests: discovery (OpenID Connect Discovery 1.0), a JWKS
// (RFC 7517), the authorization code flow with PKCE (RFC 7636) and programmable consent, signed ID tokens with
// configurable claims, userinfo, RP-initiated logout, key rotation, and per-endpoint failure injection.
package mockidp

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/idekube-project/idekube-platform/internal/testsupport/mockhttp"
)

type Endpoint string

const (
	EndpointDiscovery  Endpoint = "discovery"
	EndpointJWKS       Endpoint = "jwks"
	EndpointAuthorize  Endpoint = "authorize"
	EndpointToken      Endpoint = "token"
	EndpointUserinfo   Endpoint = "userinfo"
	EndpointEndSession Endpoint = "end_session"
)

const (
	DiscoveryPath  = "/.well-known/openid-configuration"
	jwksPath       = "/jwks"
	authorizePath  = "/authorize"
	tokenPath      = "/token"
	userinfoPath   = "/userinfo"
	endSessionPath = "/logout"

	defaultTokenTTL = time.Hour
	defaultCodeTTL  = time.Minute
)

type Config struct {
	mockhttp.ServerConfig
	// Algorithm signs ID tokens; empty means RS256, which every OpenID provider must support.
	Algorithm Algorithm
	// AllowNoPKCE accepts authorization requests without a code_challenge.
	AllowNoPKCE bool
	// TokenTTL and CodeTTL default to an hour and a minute.
	TokenTTL time.Duration
	CodeTTL  time.Duration
	// Clock defaults to time.Now.
	Clock func() time.Time
}

// Client is a registered relying party. An empty Secret makes it a public client that authenticates with PKCE alone.
type Client struct {
	ID                     string
	Secret                 string
	RedirectURIs           []string
	PostLogoutRedirectURIs []string
}

// User is who signs in. Nil EmailVerified and nil Groups leave those claims out, as providers without them do.
type User struct {
	Subject           string
	Email             string
	EmailVerified     *bool
	Name              string
	PreferredUsername string
	Groups            []string
	AMR               []string
	// Claims are added to the ID token and the userinfo response.
	Claims map[string]any
}

type AuthorizationRequest struct {
	ClientID            string
	RedirectURI         string
	Scope               string
	State               string
	Nonce               string
	CodeChallenge       string
	CodeChallengeMethod string
	Query               url.Values
}

// Consent answers an authorization request: User signs in, unless Error (an RFC 6749 §4.1.2.1 error code such as
// access_denied) is returned to the client instead.
type Consent struct {
	User             User
	Error            string
	ErrorDescription string
}

type Provider struct {
	config  Config
	issuer  string
	server  *httptest.Server
	faults  *mockhttp.Faults
	mu      sync.Mutex
	keys    []*signingKey
	clients map[string]Client
	consent func(AuthorizationRequest) Consent
	codes   map[string]*grant
	tokens  map[string]*grant
}

// grant is what an authorization code, and then its access token, stands for.
type grant struct {
	request  AuthorizationRequest
	user     User
	authTime time.Time
	expires  time.Time
	used     bool
}

// DefaultUser is who the default consent signs in.
func DefaultUser() User {
	verified := true
	return User{
		Subject:           "mock-subject",
		Email:             "mock-user@example.test",
		EmailVerified:     &verified,
		Name:              "Mock User",
		PreferredUsername: "mock-user",
		Groups:            []string{},
		AMR:               []string{"pwd"},
	}
}

// New starts a provider that serves until the test ends. Its consent signs in DefaultUser without asking.
func New(t testing.TB, config Config) *Provider {
	t.Helper()
	if config.Algorithm == "" {
		config.Algorithm = RS256
	}
	if config.TokenTTL == 0 {
		config.TokenTTL = defaultTokenTTL
	}
	if config.CodeTTL == 0 {
		config.CodeTTL = defaultCodeTTL
	}
	if config.Clock == nil {
		config.Clock = time.Now
	}
	key, err := newSigningKey(config.Algorithm)
	if err != nil {
		t.Fatal(err)
	}
	p := &Provider{
		config:  config,
		faults:  mockhttp.NewFaults(),
		keys:    []*signingKey{key},
		clients: map[string]Client{},
		codes:   map[string]*grant{},
		tokens:  map[string]*grant{},
	}
	p.SetUser(DefaultUser())
	p.server, p.issuer = mockhttp.StartServer(t, p.routes(), config.ServerConfig)
	return p
}

func (p *Provider) routes() http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern string, endpoint Endpoint, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, p.faults.Wrap(string(endpoint), handler))
	}
	handle("GET "+DiscoveryPath, EndpointDiscovery, p.discovery)
	handle("GET "+jwksPath, EndpointJWKS, p.jwks)
	handle("GET "+authorizePath, EndpointAuthorize, p.authorize)
	handle("POST "+tokenPath, EndpointToken, p.token)
	handle(userinfoPath, EndpointUserinfo, p.userinfo)
	handle("GET "+endSessionPath, EndpointEndSession, p.endSession)
	return mux
}

// Issuer is the provider's issuer identifier, the base URL without a trailing slash.
func (p *Provider) Issuer() string {
	return p.issuer
}

func (p *Provider) DiscoveryURL() string {
	return p.issuer + DiscoveryPath
}

// HTTPClient trusts the provider's certificate when it serves TLS.
func (p *Provider) HTTPClient() *http.Client {
	return p.server.Client()
}

func (p *Provider) RegisterClient(client Client) {
	p.mu.Lock()
	defer p.mu.Unlock()
	client.RedirectURIs = slices.Clone(client.RedirectURIs)
	client.PostLogoutRedirectURIs = slices.Clone(client.PostLogoutRedirectURIs)
	p.clients[client.ID] = client
}

// SetUser makes the consent sign in user without asking.
func (p *Provider) SetUser(user User) {
	p.SetConsent(func(AuthorizationRequest) Consent { return Consent{User: user} })
}

func (p *Provider) SetConsent(consent func(AuthorizationRequest) Consent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.consent = consent
}

// RotateKey signs with a new key from now on and keeps publishing the previous ones until they are retired.
func (p *Provider) RotateKey() (string, error) {
	key, err := newSigningKey(p.config.Algorithm)
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.keys = append([]*signingKey{key}, p.keys...)
	return key.id, nil
}

// RetireKey stops publishing a key that no longer signs.
func (p *Provider) RetireKey(kid string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.keys[0].id == kid {
		return errors.New("mockidp: the signing key cannot be retired; rotate first")
	}
	i := slices.IndexFunc(p.keys, func(k *signingKey) bool { return k.id == kid })
	if i < 0 {
		return fmt.Errorf("mockidp: unknown key %q", kid)
	}
	p.keys = slices.Delete(p.keys, i, i+1)
	return nil
}

func (p *Provider) SigningKeyID() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.keys[0].id
}

// Sign returns claims signed with the current key, for tokens no flow would issue (expired, foreign audience, ...).
func (p *Provider) Sign(claims map[string]any) (string, error) {
	p.mu.Lock()
	key := p.keys[0]
	p.mu.Unlock()
	return key.sign(claims)
}

func (p *Provider) InjectFault(endpoint Endpoint, fault mockhttp.Fault) {
	p.faults.Inject(string(endpoint), fault)
}

func (p *Provider) ClearFaults() {
	p.faults.Clear()
}

func (p *Provider) Requests(endpoint Endpoint) int {
	return p.faults.Requests(string(endpoint))
}
