package apiserver_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	"github.com/idekube-project/idekube-platform/internal/apiserver"
	apitestv1 "github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1"
	"github.com/idekube-project/idekube-platform/internal/apitest/gen/idekube/apitest/v1/apitestv1connect"
)

func testHTTPConfig() apiserver.HTTPConfig {
	return apiserver.HTTPConfig{Listen: "127.0.0.1:0", ReadHeaderTimeout: time.Minute, IdleTimeout: time.Minute, ShutdownTimeout: time.Minute}
}

func h2cClient() *http.Client {
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	return &http.Client{Transport: &http.Transport{Protocols: &protocols}}
}

// The HTTP server speaks HTTP/1.1 and h2c on one cleartext listener, serves gRPC clients on the root mount, and
// returns nil after a graceful shutdown.
func TestHTTPServerServesHTTP1AndH2CAndShutsDown(t *testing.T) {
	e := newEnv(t).start()
	mux := http.NewServeMux()
	mux.Handle("/api/", e.server.Handler())
	server, err := apiserver.NewHTTPServer(testHTTPConfig(), mux, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- server.Serve(ctx, listener) }()
	baseURL := "http://" + listener.Addr().String()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+"/api/v1/examples/ex-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tokenAlice)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("HTTP/1.1 GET: %v", err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ProtoMajor != 1 || !strings.Contains(string(body), "ex-1") {
		t.Errorf("HTTP/1.1 GET = %s %d %s", res.Proto, res.StatusCode, body)
	}

	client := apitestv1connect.NewExampleServiceClient(connect.NewClient(connecthttp.NewTransport(h2cClient(), baseURL+"/api", connecthttp.WithGRPC())))
	if _, err := client.GetExample(callContext(t.Context(), tokenAlice), &apitestv1.GetExampleRequest{ExampleId: "ex-1"}); err != nil {
		t.Errorf("gRPC over h2c: %v", err)
	}

	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve after shutdown = %v, want nil", err)
		}
	case <-time.After(testHTTPConfig().ShutdownTimeout):
		t.Fatal("Serve did not return after the context was canceled")
	}
}

func TestServiceHandlerServesUnprefixedProcedures(t *testing.T) {
	e := newEnv(t).start()
	server, err := apiserver.NewHTTPServer(testHTTPConfig(), e.server.ServiceHandler(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = server.Serve(ctx, listener) }()
	client := apitestv1connect.NewExampleAgentServiceClient(connect.NewClient(connecthttp.NewTransport(h2cClient(), "http://"+listener.Addr().String(), connecthttp.WithGRPC())))
	if _, err := client.ReportExample(callContext(t.Context(), tokenAgent), &apitestv1.ReportExampleRequest{ShardId: shardA, ExampleId: "ex-1"}); err != nil {
		t.Errorf("ReportExample on the root mount: %v", err)
	}
}

func TestHTTPConfigIsValidated(t *testing.T) {
	for name, mutate := range map[string]func(*apiserver.HTTPConfig){
		"empty listen":          func(c *apiserver.HTTPConfig) { c.Listen = "" },
		"no read header timout": func(c *apiserver.HTTPConfig) { c.ReadHeaderTimeout = 0 },
		"negative idle timeout": func(c *apiserver.HTTPConfig) { c.IdleTimeout = -time.Second },
		"no shutdown timeout":   func(c *apiserver.HTTPConfig) { c.ShutdownTimeout = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			config := testHTTPConfig()
			mutate(&config)
			if _, err := apiserver.NewHTTPServer(config, http.NotFoundHandler(), slog.New(slog.DiscardHandler)); err == nil {
				t.Error("invalid config accepted")
			}
		})
	}
}
