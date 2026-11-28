// Package mcp serves the control plane's stateless Model Context Protocol
// endpoint at /v1/mcp over Streamable HTTP.
package mcp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/idekube-project/idekube-platform/backend/client"
	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	mcpserver "github.com/idekube-project/idekube-platform/backend/mcp"
)

const maxMCPBodyBytes = 1 << 20

var mcpReadDeadline = 30 * time.Second

// Settings governs the control plane's /v1/mcp endpoint at runtime.
type Settings struct {
	Enabled             bool `json:"enabled" doc:"Serve the Model Context Protocol endpoint at /v1/mcp."`
	ReadOnly            bool `json:"read_only" doc:"Expose only read-only tools over /v1/mcp, even for full-access tokens."`
	AllowAdminTools     bool `json:"allow_admin_tools" advanced:"true" doc:"Expose administrative diagnostic tools to callers who hold the corresponding permissions."`
	AllowWorkspaceFiles bool `json:"allow_workspace_files" advanced:"true" doc:"Allow reading and writing files inside running workspaces through their sidecar."`
}

var Section = settings.New("mcp", "Model Context Protocol", func() Settings {
	return Settings{
		Enabled:             true,
		ReadOnly:            false,
		AllowAdminTools:     true,
		AllowWorkspaceFiles: true,
	}
})

type reqCtxKey struct{}

type reqState struct {
	client *client.Client
	opts   mcpserver.Options
}

func routes(d *module.Deps) func(*api.API) {
	return func(a *api.API) {
		streamable := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
			st := r.Context().Value(reqCtxKey{}).(reqState)
			return mcpserver.Build(st.client, st.opts)
		}, &mcp.StreamableHTTPOptions{
			Stateless:                  true,
			JSONResponse:               true,
			DisableLocalhostProtection: true,
		})

		serve := func(w http.ResponseWriter, r *http.Request) {
			cfg := Section.Of(d.Settings)
			if !cfg.Enabled {
				a.WriteError(w, r.Context(), apierr.Forbidden("mcp_disabled", "the MCP endpoint is turned off"))
				return
			}
			actor, token, err := a.Principal(r.Context(), r.Header.Get("Authorization"))
			if err != nil {
				a.WriteError(w, r.Context(), err)
				return
			}
			// Bound request body read time and size, then clear the read deadline so
			// net/http's backgroundRead does not cancel long-running MCP tool calls.
			rc := http.NewResponseController(w)
			if r.Body != nil && r.Body != http.NoBody {
				_ = rc.SetReadDeadline(time.Now().Add(mcpReadDeadline))
				raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMCPBodyBytes))
				_ = rc.SetReadDeadline(time.Time{})
				if err != nil {
					if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
						a.WriteError(w, r.Context(), apierr.New(http.StatusRequestEntityTooLarge, "request_entity_too_large", "the MCP request is too large"))
						return
					}
					if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
						a.WriteError(w, r.Context(), apierr.New(http.StatusRequestTimeout, "timeout", "the MCP request timed out"))
						return
					}
					a.WriteError(w, r.Context(), apierr.BadRequest("invalid", "invalid MCP request body"))
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(raw))
				r.ContentLength = int64(len(raw))
			} else {
				_ = rc.SetReadDeadline(time.Time{})
			}
			ip, ua := api.ClientIP(r.Context()), api.UserAgent(r.Context())
			sub := http.HandlerFunc(func(sw http.ResponseWriter, sr *http.Request) {
				if d.Guard != nil {
					if refused := d.Guard.Limit(sr, ip); refused != nil {
						a.WriteError(sw, sr.Context(), refused)
						return
					}
				}
				a.Mux.ServeHTTP(sw, api.WithClient(sr, ip, ua))
			})
			st := reqState{
				client: client.NewInProcess(sub, token, ip, ua),
				opts: mcpserver.Options{
					ReadOnly:            cfg.ReadOnly,
					AllowAdminTools:     cfg.AllowAdminTools,
					AllowWorkspaceFiles: cfg.AllowWorkspaceFiles,
					Permissions:         actor.Permissions(),
					TokenScopes:         actor.TokenScopes(),
				},
			}
			streamable.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), reqCtxKey{}, st)))
		}

		for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
			a.HandleFunc(method+" /v1/mcp", serve)
		}
	}
}

func New(d *module.Deps) *module.Module {
	return &module.Module{
		Name:     "mcp",
		Routes:   routes(d),
		Settings: []settings.Entry{Section},
	}
}
