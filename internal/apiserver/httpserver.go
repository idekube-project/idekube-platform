package apiserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"
)

type HTTPConfig struct {
	Listen            string
	ReadHeaderTimeout time.Duration
	IdleTimeout       time.Duration
	// ShutdownTimeout bounds the graceful shutdown; connections still active then are closed.
	ShutdownTimeout time.Duration
}

func (c HTTPConfig) validate() error {
	var problems []error
	if c.Listen == "" {
		problems = append(problems, errors.New("listen address is empty"))
	}
	for _, d := range []struct {
		name  string
		value time.Duration
	}{
		{"readHeaderTimeout", c.ReadHeaderTimeout},
		{"idleTimeout", c.IdleTimeout},
		{"shutdownTimeout", c.ShutdownTimeout},
	} {
		if d.value <= 0 {
			problems = append(problems, fmt.Errorf("%s %s must be positive", d.name, d.value))
		}
	}
	if err := errors.Join(problems...); err != nil {
		return fmt.Errorf("apiserver: http config: %w", err)
	}
	return nil
}

// HTTPServer serves HTTP/1.1 and HTTP/2 over cleartext (h2c, prior knowledge); TLS terminates upstream. There is no
// read or write timeout, because streaming RPCs are long-lived.
type HTTPServer struct {
	server          *http.Server
	shutdownTimeout time.Duration
}

func NewHTTPServer(config HTTPConfig, handler http.Handler, logger *slog.Logger) (*HTTPServer, error) {
	if err := config.validate(); err != nil {
		return nil, err
	}
	if handler == nil || logger == nil {
		return nil, errors.New("apiserver: http server needs a handler and a logger")
	}
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	return &HTTPServer{
		server: &http.Server{
			Addr:              config.Listen,
			Handler:           handler,
			Protocols:         &protocols,
			ReadHeaderTimeout: config.ReadHeaderTimeout,
			IdleTimeout:       config.IdleTimeout,
			ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		},
		shutdownTimeout: config.ShutdownTimeout,
	}, nil
}

// ListenAndServe listens on the configured address and serves until ctx is done; see Serve.
func (s *HTTPServer) ListenAndServe(ctx context.Context) error {
	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(ctx, "tcp", s.server.Addr)
	if err != nil {
		return fmt.Errorf("apiserver: listen on %s: %w", s.server.Addr, err)
	}
	return s.Serve(ctx, listener)
}

// Serve serves on listener until ctx is done, then stops accepting and waits up to the shutdown timeout for active
// requests before closing the remaining connections. It returns nil after a graceful shutdown.
func (s *HTTPServer) Serve(ctx context.Context, listener net.Listener) error {
	served := make(chan error, 1)
	go func() { served <- s.server.Serve(listener) }()
	select {
	case err := <-served:
		return fmt.Errorf("apiserver: serve: %w", err)
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.shutdownTimeout)
	defer cancel()
	if err := s.server.Shutdown(shutdownCtx); err != nil {
		return errors.Join(fmt.Errorf("apiserver: graceful shutdown: %w", err), s.server.Close())
	}
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("apiserver: serve: %w", err)
	}
	return nil
}
