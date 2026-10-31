// Package server assembles the API server role of idekube-platform: the Connect API under /api/ on server.listen.
package server

import (
	"context"
	"fmt"
	"net"
	"net/http"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/config"
	"github.com/idekube-project/idekube-platform/internal/core/db"
	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

const tracerName = "github.com/idekube-project/idekube-platform/internal/server"

type Server struct {
	process  *bootstrap.Process
	http     *apiserver.HTTPServer
	listener net.Listener
}

var _ bootstrap.Role = (*Server)(nil)

// New binds server.listen. The API has no services yet and no principal resolvers or authorizer, so every RPC is
// denied; paths outside /api/ are not found until the console is served.
func New(ctx context.Context, process *bootstrap.Process) (*Server, error) {
	c := process.Config
	idempotency, err := db.NewIdempotencyStore(db.IdempotencyConfig{TTL: c.DB.Idempotency.TTL})
	if err != nil {
		return nil, err
	}
	proxyHeader, err := trustedProxyHeader(c.Auth.TrustedProxyHeader)
	if err != nil {
		return nil, err
	}
	api, err := apiserver.New(apiserver.Config{TrustedProxies: c.Auth.TrustedProxies, TrustedProxyHeader: proxyHeader}, apiserver.Dependencies{
		Auditor:     process.Auditor,
		AuditAction: observability.ActionFromRPC,
		TxRunner:    process.TxRunner,
		Idempotency: idempotency,
		Registerer:  process.Registry,
		Tracer:      process.Tracing.Tracer(tracerName),
		Propagator:  process.Tracing.Propagator(),
		Logger:      process.Logger,
	})
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("/api/", api.Handler())
	mux.Handle("/", http.NotFoundHandler())
	httpServer, err := apiserver.NewHTTPServer(bootstrap.HTTPConfig(c.Server.Listen, c.Server), mux, process.Logger)
	if err != nil {
		return nil, err
	}
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", c.Server.Listen)
	if err != nil {
		return nil, fmt.Errorf("server: listen for the API on %s: %w", c.Server.Listen, err)
	}
	return &Server{process: process, http: httpServer, listener: listener}, nil
}

func trustedProxyHeader(header config.TrustedProxyHeader) (apiserver.TrustedProxyHeader, error) {
	switch header {
	case config.TrustedProxyHeaderXForwarded:
		return apiserver.TrustedProxyHeaderXForwarded, nil
	case config.TrustedProxyHeaderForwarded:
		return apiserver.TrustedProxyHeaderForwarded, nil
	}
	return 0, fmt.Errorf("server: unknown auth.trustedProxyHeader %q", header)
}

func (s *Server) Addr() net.Addr {
	return s.listener.Addr()
}

// Run serves until ctx ends, then stops accepting and lets active requests finish within server.shutdownTimeout.
func (s *Server) Run(ctx context.Context) error {
	s.process.Logger.InfoContext(ctx, "serving the API", "listen", s.Addr().String())
	return s.http.Serve(ctx, s.listener)
}
