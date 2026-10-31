// Package mockhttp holds what the in-process HTTP mocks of external services share: per-endpoint failure injection
// and request counting, opaque tokens, and PKCE (RFC 7636).
package mockhttp

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	PKCEMethodS256  = "S256"
	PKCEMethodPlain = "plain"
)

var pkceVerifierPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)

// Fault replaces or delays the responses of one endpoint.
type Fault struct {
	// Status, when not zero, is sent with Header and Body instead of the endpoint's response.
	Status int
	Header http.Header
	Body   string
	// Delay holds the response back; it ends early when the client gives up.
	Delay time.Duration
	// Times is how many requests the fault affects; zero means every request until it is cleared.
	Times int
}

// Faults is the failure injection and request count of every endpoint of one mock server.
type Faults struct {
	mu       sync.Mutex
	armed    map[string]*Fault
	requests map[string]int
}

func NewFaults() *Faults {
	return &Faults{armed: map[string]*Fault{}, requests: map[string]int{}}
}

// Inject arms fault for endpoint, replacing a fault armed before.
func (f *Faults) Inject(endpoint string, fault Fault) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fault.Header = fault.Header.Clone()
	f.armed[endpoint] = &fault
}

func (f *Faults) Clear() {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.armed)
}

// Requests counts the requests endpoint received, including those a fault answered.
func (f *Faults) Requests(endpoint string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[endpoint]
}

func (f *Faults) take(endpoint string) (Fault, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests[endpoint]++
	armed, ok := f.armed[endpoint]
	if !ok {
		return Fault{}, false
	}
	fault := *armed
	if armed.Times > 0 {
		armed.Times--
		if armed.Times == 0 {
			delete(f.armed, endpoint)
		}
	}
	return fault, true
}

// Wrap counts the requests of endpoint and applies its armed fault before next runs.
func (f *Faults) Wrap(endpoint string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fault, ok := f.take(endpoint)
		if !ok {
			next(w, r)
			return
		}
		if fault.Delay > 0 {
			timer := time.NewTimer(fault.Delay)
			select {
			case <-timer.C:
			case <-r.Context().Done():
				timer.Stop()
				return
			}
		}
		if fault.Status == 0 {
			next(w, r)
			return
		}
		maps.Copy(w.Header(), fault.Header)
		w.WriteHeader(fault.Status)
		_, _ = w.Write([]byte(fault.Body))
	}
}

// Token returns prefix followed by 128 random bits in base32.
func Token(prefix string) string {
	return prefix + rand.Text()
}

// NewPKCEVerifier returns a random code verifier of 52 unreserved characters.
func NewPKCEVerifier() string {
	return rand.Text() + rand.Text()
}

// PKCEChallenge is the S256 code challenge of verifier.
func PKCEChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// VerifyPKCE checks verifier against the challenge and method of the authorization request.
func VerifyPKCE(method, challenge, verifier string) error {
	if !pkceVerifierPattern.MatchString(verifier) {
		return errors.New("code_verifier must be 43 to 128 unreserved characters")
	}
	var derived string
	switch method {
	case PKCEMethodS256:
		derived = PKCEChallenge(verifier)
	case PKCEMethodPlain:
		derived = verifier
	default:
		return fmt.Errorf("unsupported code_challenge_method %q", method)
	}
	if derived != challenge {
		return errors.New("code_verifier does not match the code_challenge")
	}
	return nil
}

// WriteJSON sends value as a JSON response with status.
func WriteJSON(w http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// Redirect sends a 302 to target with params added to the query target already has.
func Redirect(w http.ResponseWriter, r *http.Request, target string, params url.Values) {
	u, err := url.Parse(target)
	if err != nil {
		http.Error(w, "invalid redirect target", http.StatusBadRequest)
		return
	}
	query := u.Query()
	for key, values := range params {
		query[key] = values
	}
	u.RawQuery = query.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

// RedirectError returns an authorization error to the client's redirect URI (RFC 6749 §4.1.2.1).
func RedirectError(w http.ResponseWriter, r *http.Request, redirectURI, state, code, description string) {
	params := url.Values{"error": {code}}
	if state != "" {
		params.Set("state", state)
	}
	if description != "" {
		params.Set("error_description", description)
	}
	Redirect(w, r, redirectURI, params)
}

// ServerConfig says how a mock server listens and which URL it gives out in its documents and redirects.
type ServerConfig struct {
	TLS bool
	// Listener, when set, replaces the loopback listener, for example to bind an address a kind cluster can reach.
	Listener net.Listener
	// PublicURL, when set, is the base URL in place of the listener's address, for clients that reach the server
	// through another address.
	PublicURL string
}

// StartServer serves handler until the test ends and returns the server and its base URL without a trailing slash.
func StartServer(t testing.TB, handler http.Handler, config ServerConfig) (*httptest.Server, string) {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	if config.Listener != nil {
		if err := server.Listener.Close(); err != nil {
			t.Fatalf("mockhttp: close the default listener: %v", err)
		}
		server.Listener = config.Listener
	}
	if config.TLS {
		server.StartTLS()
	} else {
		server.Start()
	}
	t.Cleanup(server.Close)
	if config.PublicURL != "" {
		return server, strings.TrimSuffix(config.PublicURL, "/")
	}
	return server, server.URL
}
