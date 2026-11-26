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

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/guard"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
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
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		// Known before the request is refused or served, for its log and metrics.
		handler, pattern := a.Mux.Handler(r)
		defer func() {
			recovered := recover()
			aborted := false
			if err, ok := recovered.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				aborted = true
			} else if caught := safe.Catch("http", recovered); caught != nil {
				a.log.ErrorContext(r.Context(), "request panicked", "error", caught, "path", r.URL.Path)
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
			observe(r.Method, route, rec.status, took)
			a.access(r, route, client, rec.status, took)
			if aborted {
				panic(http.ErrAbortHandler)
			}
		}()
		if refused := protect.Limit(r, client); refused != nil {
			writeError(rec, refused)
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
// logged without its query, which may carry codes and tickets.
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
	a.requests.Log(r.Context(), level, "request", "method", r.Method, "route", route, "path", r.URL.Path,
		"status", status, "duration_ms", took.Milliseconds(), "client", client, "slow", slow)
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
