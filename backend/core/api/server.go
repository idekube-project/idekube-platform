package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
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

// The API sits behind the ingress and trusts it: the client is the leftmost
// X-Forwarded-For entry.
func clientIP(r *http.Request) string {
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		first, _, _ := strings.Cut(forwarded, ",")
		return strings.TrimSpace(first)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// Observer is told about every finished request.
type Observer func(method, route string, status int, took time.Duration)

// Handler serves the API: it remembers the client, answers unknown routes
// with an error body, recovers from panics and reports each request.
func (a *API) Handler(observe Observer) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		ctx := context.WithValue(r.Context(), clientIPKey{}, clientIP(r))
		r = r.WithContext(context.WithValue(ctx, userAgentKey{}, r.UserAgent()))
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if failure := recover(); failure != nil {
				if err, ok := failure.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(failure)
				}
				a.log.ErrorContext(r.Context(), "panic", "error", failure, "path", r.URL.Path)
				writeError(rec, apierr.Internal())
			}
			route := "unmatched"
			if _, pattern, ok := strings.Cut(r.Pattern, " "); ok {
				route = pattern
			}
			observe(r.Method, route, rec.status, time.Since(started))
		}()
		if handler, pattern := a.Mux.Handler(r); pattern == "" {
			unmatched(rec, r, handler)
			return
		}
		a.Mux.ServeHTTP(rec, r)
	})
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
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(err.Status)
	_ = json.NewEncoder(w).Encode(err)
}
