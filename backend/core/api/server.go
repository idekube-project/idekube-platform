package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/guard"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/metrics"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/safe"
	"github.com/idekube-project/idekube-platform/backend/core/security"
)

type (
	clientIPKey  struct{}
	userAgentKey struct{}
)

// UserAgent is the User-Agent of the request ctx belongs to; empty outside a request.
func UserAgent(ctx context.Context) string {
	agent, _ := ctx.Value(userAgentKey{}).(string)
	return agent
}

// ClientIP is the address of the client that issued the request ctx belongs
// to, for audit records; empty outside a request.
func ClientIP(ctx context.Context) string {
	ip, _ := ctx.Value(clientIPKey{}).(string)
	return ip
}

// WithClient returns a copy of r carrying ip and userAgent in its context so
// internal sub-requests preserve client attribution in audit records.
func WithClient(r *http.Request, ip, userAgent string) *http.Request {
	ctx := r.Context()
	if ip != "" {
		ctx = context.WithValue(ctx, clientIPKey{}, ip)
	}
	if userAgent != "" {
		ctx = context.WithValue(ctx, userAgentKey{}, userAgent)
	}
	return r.WithContext(ctx)
}

var requestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// requestOf takes the id the ingress gave the request, or makes one.
func requestOf(r *http.Request) string {
	if id := r.Header.Get("X-Request-ID"); requestID.MatchString(id) {
		return id
	}
	return security.Token(12)
}

// secure are the headers of every API response: nothing it answers is to be
// sniffed, framed, cached or leak its URL; a handler may still set its own.
func secure(h http.Header) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
}

type recorder struct {
	http.ResponseWriter
	status int
	// Whether the response has begun, after which its status is sent.
	wrote bool
}

func (r *recorder) WriteHeader(status int) {
	r.status, r.wrote = status, true
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.wrote = true
	return r.ResponseWriter.Write(b)
}

// Flush sends what was written so far, e.g. of a streamed export.
func (r *recorder) Flush() {
	r.wrote = true
	_ = http.NewResponseController(r.ResponseWriter).Flush()
}

func (r *recorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// Observer is told about every finished request.
type Observer func(method, route string, status int, took time.Duration)

// Handler serves the API: it remembers the client, limits its rate, answers
// unknown routes with an error body, recovers from panics and reports and
// logs each request.
func (a *API) Handler(observe Observer, protect *guard.Guard) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		client, id := protect.ClientIP(r), requestOf(r)
		ctx := context.WithValue(r.Context(), clientIPKey{}, client)
		ctx = context.WithValue(ctx, userAgentKey{}, r.UserAgent())
		r = r.WithContext(logging.WithRequest(ctx, id))
		secure(w.Header())
		w.Header().Set("X-Request-ID", id)
		origin := r.Header.Get("Origin")
		corsAllowed := strings.HasPrefix(r.URL.Path, "/v1/") && platform.AllowsCORSOrigin(a.settings, origin)
		if corsAllowed {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Vary", "Origin")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			h.Set("Access-Control-Max-Age", "600")
		}
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		// Known before the request is refused or served, for its log and metrics.
		handler, pattern := a.Mux.Handler(r)
		defer func() {
			recovered := recover()
			aborted := false
			if err, ok := recovered.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				aborted = true
			} else if caught := safe.Catch("http", recovered); caught != nil {
				a.log.ErrorContext(r.Context(), "request panicked", "error", caught, "path", redactPath(r.URL.Path))
				// Once the response began, its status is sent: cut it short instead.
				aborted = rec.wrote
				if !aborted {
					writeError(rec, apierr.Internal())
				}
			}
			route := "unmatched"
			if _, path, ok := strings.Cut(pattern, " "); ok {
				route = path
			}
			took := time.Since(started)
			observe(metrics.NormalizeMethod(r.Method), route, rec.status, took)
			a.access(r, route, client, rec.status, took)
			if aborted {
				panic(http.ErrAbortHandler)
			}
		}()
		if refused := protect.Limit(r, client); refused != nil {
			writeError(rec, refused)
			return
		}
		if corsAllowed && r.Method == http.MethodOptions {
			rec.WriteHeader(http.StatusNoContent)
			return
		}
		if pattern == "" {
			unmatched(rec, r, handler)
			return
		}
		a.Mux.ServeHTTP(rec, r)
	})
}

// access logs a finished request as the logging settings ask. The path is
// logged without its query and with bearer-like path segments redacted so
// capability tokens never land in log sinks.
func (a *API) access(r *http.Request, route, client string, status int, took time.Duration) {
	cfg := Logging.Of(a.settings)
	slow := cfg.SlowRequestMS > 0 && took >= time.Duration(cfg.SlowRequestMS)*time.Millisecond
	level := slog.LevelInfo
	switch {
	case status >= http.StatusInternalServerError:
		level = slog.LevelError
	case status >= http.StatusBadRequest || slow:
		level = slog.LevelWarn
	}
	if cfg.AccessLog == "off" || cfg.AccessLog == "errors" && level == slog.LevelInfo {
		return
	}
	a.requests.Log(r.Context(), level, "request", "method", r.Method, "route", route, "path", redactPath(r.URL.Path),
		"status", status, "duration_ms", took.Milliseconds(), "client", client, "slow", slow)
}

// redactPath masks bearer/capability token segments in URL paths (such as
// /v1/canvas/deep-links/<token>, JWTs, API tokens, or high-entropy opaque
// tokens) while preserving ordinary route segments, short IDs and UUIDs.
func redactPath(path string) string {
	if path == "" || path == "/" {
		return path
	}
	parts := strings.Split(path, "/")
	changed := false
	redactNext := false
	for i, seg := range parts {
		if seg == "" {
			continue
		}
		if redactNext {
			parts[i] = "[REDACTED]"
			changed = true
			redactNext = false
			continue
		}
		switch seg {
		case "deep-links", "tickets", "magic-links":
			redactNext = true
			continue
		}
		if looksLikeToken(seg) {
			parts[i] = "[REDACTED]"
			changed = true
		}
	}
	if !changed {
		return path
	}
	return strings.Join(parts, "/")
}

func looksLikeToken(seg string) bool {
	if strings.HasPrefix(seg, "idk_") {
		return true
	}
	// JWT: three non-empty dot-separated base64url segments starting with "eyJ".
	if len(seg) >= 20 && strings.HasPrefix(seg, "eyJ") && strings.Count(seg, ".") == 2 {
		return true
	}
	if len(seg) < 24 {
		return false
	}
	// Preserve canonical 36-character hyphenated UUIDs; unhyphenated 32-char
	// hex strings are treated as opaque tokens and redacted.
	if len(seg) == 36 && seg[8] == '-' {
		if _, err := uuid.Parse(seg); err == nil {
			return false
		}
	}
	var hasLower, hasUpper, hasDigit, allHex bool
	allHex = true
	for i := range len(seg) {
		c := seg[i]
		switch {
		case c >= 'a' && c <= 'z':
			hasLower = true
			if c > 'f' {
				allHex = false
			}
		case c >= 'A' && c <= 'Z':
			hasUpper = true
			if c > 'F' {
				allHex = false
			}
		case c >= '0' && c <= '9':
			hasDigit = true
		case c == '-' || c == '_':
			allHex = false
		default:
			return false
		}
	}
	if allHex && len(seg) >= 32 {
		return true
	}
	return hasLower && hasUpper && hasDigit
}

// unmatched answers like the mux would, 404 or 405, but with an error body.
func unmatched(w http.ResponseWriter, r *http.Request, mux http.Handler) {
	p := &probe{header: http.Header{}, status: http.StatusOK}
	mux.ServeHTTP(p, r)
	if allow := p.header.Get("Allow"); allow != "" {
		w.Header().Set("Allow", allow)
	}
	writeError(w, apierr.New(p.status, apierr.CodeFor(p.status), "%s", http.StatusText(p.status)))
}

// probe captures the status and headers a handler answers with, discarding the body.
type probe struct {
	header http.Header
	status int
}

func (p *probe) Header() http.Header         { return p.header }
func (p *probe) Write(b []byte) (int, error) { return len(b), nil }
func (p *probe) WriteHeader(status int)      { p.status = status }

func writeError(w http.ResponseWriter, err *apierr.Error) {
	maps.Copy(w.Header(), err.GetHeaders())
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(err.Status)
	_ = json.NewEncoder(w).Encode(err)
}
