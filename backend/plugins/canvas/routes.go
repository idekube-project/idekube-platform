package canvas

import (
	"context"
	"net/http"

	"github.com/idekube-project/idekube-platform/backend/core/api"
)

func (c *Canvas) routes(a *api.API) {
	c.platformRoutes(a)
	c.launchRoutes(a)
	c.activityRoutes(a)
	c.connectionRoutes(a)
	a.HandleFunc("GET /v1/canvas/oauth/callback", c.callback)
	api.Register(a, api.Operation(http.MethodGet, "/v1/canvas/jwks", "canvas_jwks", "canvas"), api.Public,
		func(ctx context.Context, _ *api.Request, _ *struct{}) (*api.Body[struct {
			Keys []jwk `json:"keys"`
		}], error) {
			keys, err := c.jwks(ctx)
			return api.Reply(struct {
				Keys []jwk `json:"keys"`
			}{keys}), err
		})
}
