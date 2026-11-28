// Package client is the Go SDK for the IDEKube Platform REST API and workspace sidecar API.
//
// It carries no cluster, database or server dependencies so command-line tools,
// MCP servers and external integrations stay small and portable.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/outbound"
)

// ErrorDetail pinpoints one validation failure inside an APIError.
type ErrorDetail struct {
	Location string `json:"location"`
	Message  string `json:"message"`
}

// APIError is an error response returned by the IDEKube API.
type APIError struct {
	Status     int           `json:"-"`
	Code       string        `json:"code"`
	Message    string        `json:"message"`
	Details    []ErrorDetail `json:"details,omitempty"`
	RetryAfter int           `json:"-"`
}

func (e *APIError) Error() string {
	if e.Code != "" && e.Message != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("HTTP %d", e.Status)
}

// IsCode reports whether err is an APIError with the given machine-readable code.
func IsCode(err error, code string) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Code == code
}

// IsNotFound reports whether err is a 404 APIError.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && (apiErr.Status == http.StatusNotFound || apiErr.Code == "not_found")
}

// Option customizes a Client.
type Option func(*Client)

// WithHTTPClient sets the underlying HTTP client used for control-plane and sidecar calls.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.HTTP = hc
		}
	}
}

// WithUserAgent overrides the User-Agent header sent with requests.
func WithUserAgent(ua string) Option {
	return func(c *Client) { c.UserAgent = ua }
}

// Client talks to an IDEKube Platform installation.
type Client struct {
	BaseURL   string
	Token     string
	HTTP      *http.Client
	UserAgent string

	sidecarMu     sync.Mutex
	sidecarTokens map[string]WorkspaceToken
}

// New constructs a Client targeting baseURL with an optional bearer token.
func New(baseURL, token string, opts ...Option) *Client {
	c := &Client{
		BaseURL:       strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Token:         strings.TrimSpace(token),
		HTTP:          &http.Client{Timeout: 60 * time.Second},
		UserAgent:     "idekube-client/1.0",
		sidecarTokens: map[string]WorkspaceToken{},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

var safeOutboundTransport = outbound.NewTransport(outbound.Options{})

type handlerTransport struct {
	handler   http.Handler
	fallback  http.RoundTripper
	clientIP  string
	userAgent string
}

func (t handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "http" || req.URL.Host != "idekube.local" {
		rt := t.fallback
		if rt == nil {
			rt = safeOutboundTransport
		}
		return rt.RoundTrip(req)
	}
	clone := req.Clone(req.Context())
	clone.RequestURI = clone.URL.RequestURI()
	if t.clientIP != "" {
		clone.RemoteAddr = t.clientIP + ":0"
		clone.Header.Set("X-Forwarded-For", t.clientIP)
	}
	if t.userAgent != "" && clone.Header.Get("User-Agent") == "" {
		clone.Header.Set("User-Agent", t.userAgent)
	}
	rec := httptest.NewRecorder()
	t.handler.ServeHTTP(rec, clone)
	return rec.Result(), nil
}

// NewInProcess constructs a Client that dispatches control-plane requests directly
// to handler in memory without a network hop, preserving transactions, rate limits,
// scoped-token enforcement and audit client IPs. Outbound sidecar HTTP calls use
// an SSRF-safe public-only transport and never follow redirects automatically to
// prevent SSRF pivots and DNS rebinding.
func NewInProcess(handler http.Handler, token, clientIP, userAgent string) *Client {
	hc := &http.Client{
		Transport:     handlerTransport{handler: handler, fallback: safeOutboundTransport, clientIP: clientIP, userAgent: userAgent},
		CheckRedirect: outbound.NoRedirect,
		Timeout:       60 * time.Second,
	}
	return New("http://idekube.local", token, WithHTTPClient(hc), WithUserAgent(userAgent))
}

func (c *Client) endpoint(path string, query url.Values) string {
	u := c.BaseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	return u
}

// Stream executes an HTTP request and returns the open response when status is 2xx.
// Non-2xx responses are decoded into *APIError and closed before returning.
func (c *Client) Stream(ctx context.Context, method, path string, query url.Values, body io.Reader, contentType string, extraHeaders map[string]string) (*http.Response, error) {
	target := path
	if !strings.HasPrefix(path, "http://") && !strings.HasPrefix(path, "https://") {
		target = c.endpoint(path, query)
	} else if len(query) > 0 {
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target += sep + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if c.Token != "" && !strings.HasPrefix(path, "http://") && !strings.HasPrefix(path, "https://") {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	return nil, decodeError(resp)
}

func decodeError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	apiErr := &APIError{Status: resp.StatusCode}
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		apiErr.RetryAfter, _ = strconv.Atoi(ra)
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, apiErr); err == nil && (apiErr.Code != "" || apiErr.Message != "") {
			return apiErr
		}
		apiErr.Message = strings.TrimSpace(string(raw))
	}
	if apiErr.Message == "" {
		apiErr.Message = http.StatusText(resp.StatusCode)
	}
	return apiErr
}

// GetJSON performs a GET request and unmarshals the JSON response into O.
func GetJSON[O any](ctx context.Context, c *Client, path string, query url.Values) (O, error) {
	var zero O
	resp, err := c.Stream(ctx, http.MethodGet, path, query, nil, "", nil)
	if err != nil {
		return zero, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNoContent {
		return zero, nil
	}
	var out O
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return zero, err
	}
	return out, nil
}

// DoJSON performs a request with an optional JSON body and unmarshals the JSON response into O.
func DoJSON[O any](ctx context.Context, c *Client, method, path string, query url.Values, in any) (O, error) {
	var zero O
	var reader io.Reader
	contentType := ""
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return zero, err
		}
		reader = bytes.NewReader(raw)
		contentType = "application/json"
	}
	resp, err := c.Stream(ctx, method, path, query, reader, contentType, nil)
	if err != nil {
		return zero, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNoContent {
		return zero, nil
	}
	var out O
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil && !errors.Is(err, io.EOF) {
		return zero, err
	}
	return out, nil
}

// DoNoContent performs a request with an optional JSON body and discards any response body.
func DoNoContent(ctx context.Context, c *Client, method, path string, query url.Values, in any) error {
	_, err := DoJSON[struct{}](ctx, c, method, path, query, in)
	return err
}
