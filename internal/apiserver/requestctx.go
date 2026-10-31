package apiserver

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/oklog/ulid/v2"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/propagation"

	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

const (
	HeaderRequestID      = "X-Request-Id"
	HeaderIdempotencyKey = "Idempotency-Key"

	maxRequestIDLength = 128
)

// requestInfo is what the HTTP layer learned about a request, for the interceptor that has no *http.Request.
type requestInfo struct {
	host      string
	clientIP  string
	userAgent string
	// authRequest is a body-less copy of the request whose Host is the effective request host, for principal resolvers.
	authRequest *http.Request
}

type requestInfoKey struct{}

// RequestHost returns the effective host of the request: Host or :authority, or the forwarded host when the
// connection came from a trusted proxy. It is "" outside a request served by this package.
func RequestHost(ctx context.Context) string {
	info, _ := ctx.Value(requestInfoKey{}).(*requestInfo)
	if info == nil {
		return ""
	}
	return info.host
}

func requestInfoFrom(ctx context.Context) *requestInfo {
	info, _ := ctx.Value(requestInfoKey{}).(*requestInfo)
	return info
}

type requestContext struct {
	trustedProxies     []netip.Prefix
	trustedProxyHeader TrustedProxyHeader
	logger             *slog.Logger
	propagator         propagation.TextMapPropagator
	ignoredHosts       prometheus.Counter
	next               http.Handler
}

func (h *requestContext) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	requestID := r.Header.Get(HeaderRequestID)
	if !validRequestID(requestID) {
		requestID = newID()
	}
	w.Header().Set(HeaderRequestID, requestID)
	ctx := observability.WithRequestID(r.Context(), requestID)
	ctx = observability.WithLogger(ctx, h.logger)
	ctx = h.propagator.Extract(ctx, propagation.HeaderCarrier(r.Header))

	origin, err := h.resolveOrigin(r)
	if err != nil {
		observability.Logger(ctx).Warn("rejected forwarded headers from a trusted proxy", observability.FieldError, err)
		http.Error(w, "malformed forwarded header", http.StatusBadRequest)
		return
	}
	authRequest := r.WithContext(ctx)
	authRequest.Host = origin.host
	authRequest.Body = http.NoBody
	ctx = context.WithValue(ctx, requestInfoKey{}, &requestInfo{
		host:        origin.host,
		clientIP:    origin.clientIP,
		userAgent:   r.UserAgent(),
		authRequest: authRequest,
	})
	h.next.ServeHTTP(w, r.WithContext(ctx))
}

type origin struct {
	host, clientIP string
}

// resolveOrigin trusts forwarded headers only from a peer inside the trusted-proxy CIDRs, and only those of the
// configured family; forwarded host headers from any other peer are ignored and counted.
func (h *requestContext) resolveOrigin(r *http.Request) (origin, error) {
	peer, peerOK := peerAddr(r.RemoteAddr)
	o := origin{host: r.Host}
	if peerOK {
		o.clientIP = peer.String()
	}
	forwarded := forwardedHeaders(r.Header)
	if !peerOK || !slices.ContainsFunc(h.trustedProxies, func(p netip.Prefix) bool { return p.Contains(peer) }) {
		if forwarded.hasHost() {
			h.ignoredHosts.Inc()
		}
		return o, nil
	}
	host, clientIP, err := forwarded.last(h.trustedProxyHeader)
	if err != nil {
		return origin{}, err
	}
	if host != "" {
		o.host = host
	}
	if clientIP != "" {
		o.clientIP = clientIP
	}
	return o, nil
}

func peerAddr(remoteAddr string) (netip.Addr, bool) {
	addrPort, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	return addrPort.Addr().Unmap(), true
}

func validRequestID(id string) bool {
	if id == "" || len(id) > maxRequestIDLength {
		return false
	}
	return !strings.ContainsFunc(id, func(c rune) bool {
		return !isASCIIAlphanumeric(c) && !strings.ContainsRune("._:-", c)
	})
}

// newID returns a lowercase ULID.
func newID() string {
	return strings.ToLower(ulid.Make().String())
}
