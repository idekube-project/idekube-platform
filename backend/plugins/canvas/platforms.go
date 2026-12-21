package canvas

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/outbound"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/plugins/canvas/store"
)

// A registration link is good for this long, and once.
const registrationTTL = time.Hour

type PlatformOut struct {
	ID       uuid.UUID `json:"id"`
	Title    string    `json:"title"`
	Issuer   string    `json:"issuer"`
	ClientID string    `json:"client_id"`
	BaseURL  string    `json:"base_url"`
	// Whether teachers can pick course files: a developer key for the REST API is set.
	APIClientID string    `json:"api_client_id" doc:"The developer key teachers pick course files through; empty when they cannot."`
	CreatedAt   time.Time `json:"created_at"`
}

func platformOut(p store.CanvasPlatform) PlatformOut {
	return PlatformOut{
		ID: p.ID, Title: p.Title, Issuer: p.Issuer, ClientID: p.ClientID, BaseURL: p.BaseURL,
		APIClientID: p.APIClientID, CreatedAt: p.CreatedAt,
	}
}

type PlatformIn struct {
	Title    string `json:"title" minLength:"1" maxLength:"128"`
	Issuer   string `json:"issuer" minLength:"1" maxLength:"512"`
	ClientID string `json:"client_id" minLength:"1" maxLength:"255"`
	BaseURL  string `json:"base_url" maxLength:"512" doc:"Where the installation is served."`
	AuthURL  string `json:"auth_url" maxLength:"512" doc:"Its OIDC authorization endpoint."`
	TokenURL string `json:"token_url" maxLength:"512"`
	JWKSURL  string `json:"jwks_url" maxLength:"512"`
}

type PlatformUpdate struct {
	Title           string          `json:"title" minLength:"1" maxLength:"128"`
	APIClientID     string          `json:"api_client_id" maxLength:"255"`
	APIClientSecret settings.Secret `json:"api_client_secret"`
}

type LinkOut struct {
	URL       string    `json:"url" doc:"What to paste into the LMS to register the platform, good once within an hour."`
	ExpiresAt time.Time `json:"expires_at"`
	// Where the LMS reaches the platform: what to enter when registering by hand.
	Login  string `json:"login"`
	Launch string `json:"launch"`
	JWKS   string `json:"jwks"`
}

func (c *Canvas) registrationKey(link string) string {
	return c.d.Bus.Key("canvas", "registration", link)
}

func (c *Canvas) endpoints() (login, launch, jwks string) {
	base := platform.ExternalURL(c.d.Settings)
	return base + "/v1/canvas/login", base + "/v1/canvas/launch", base + "/v1/canvas/jwks"
}

func (c *Canvas) platformRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "canvas") }

	api.Register(a, op(http.MethodGet, "/v1/canvas/platforms", "list_canvas_platforms"), api.Require(Manage),
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]PlatformOut], error) {
			rows, err := store.New(r.Tx).ListPlatforms(ctx)
			out := make([]PlatformOut, len(rows))
			for i, row := range rows {
				out[i] = platformOut(row)
			}
			return api.Reply(out), err
		})

	link := op(http.MethodPost, "/v1/canvas/registrations", "create_canvas_registration")
	link.Description = "A link that registers the platform with an LMS that supports LTI dynamic registration, " +
		"such as Canvas: an administrator of the LMS pastes it there."
	api.Register(a, link, api.Require(Manage),
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[LinkOut], error) {
			base, err := platform.RequireExternalURL(c.d.Settings)
			if err != nil {
				return nil, err
			}
			token := security.Token(24)
			client := c.d.Bus.Client
			if err := client.Do(ctx, client.B().Set().Key(c.registrationKey(token)).Value(r.Actor.ID.String()).
				Ex(registrationTTL).Build()).Error(); err != nil {
				return nil, err
			}
			login, launch, jwks := c.endpoints()
			return api.Reply(LinkOut{
				URL: base + "/v1/canvas/register?" + url.Values{"link": {token}}.Encode(), ExpiresAt: time.Now().Add(registrationTTL),
				Login: login, Launch: launch, JWKS: jwks,
			}), nil
		})

	added := api.Created(op(http.MethodPost, "/v1/canvas/platforms", "create_canvas_platform"))
	added.Description = "Register an LMS by hand, with what its administrators give for the tool."
	api.Register(a, added, api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *struct{ Body PlatformIn }) (*api.Body[PlatformOut], error) {
			b := in.Body
			allowPrivate := c.allowPrivate()
			for _, field := range []struct {
				name, value string
				checkIP     bool
			}{
				{"base_url", b.BaseURL, true},
				{"auth_url", b.AuthURL, false},
				{"token_url", b.TokenURL, true},
				{"jwks_url", b.JWKSURL, true},
			} {
				if _, err := validatePlatformEndpoint(ctx, field.value, allowPrivate || !field.checkIP, false); err != nil {
					if errors.Is(err, outbound.ErrNotPublic) {
						return nil, apierr.Invalid("%s: the LMS address is not a public address", field.name)
					}
					return nil, apierr.Invalid("%s: not an http(s) URL", field.name)
				}
			}
			row, err := store.New(r.Tx).SavePlatform(ctx, store.SavePlatformParams{
				Title: b.Title, Issuer: b.Issuer, ClientID: b.ClientID, BaseURL: strings.TrimRight(b.BaseURL, "/"),
				AuthURL: b.AuthURL, TokenURL: b.TokenURL, JWKSURL: b.JWKSURL,
			})
			if err != nil {
				return nil, err
			}
			c.platformsChanged(r.Tx)
			return api.Reply(platformOut(row)), c.d.Audit.Record(ctx, r.Tx, r.Actor, "canvas.register", row.ID.String(),
				audit.Detail{"title": row.Title, "issuer": row.Issuer})
		})

	api.Register(a, op(http.MethodPut, "/v1/canvas/platforms/{platform_id}", "update_canvas_platform"), api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			PlatformID uuid.UUID `path:"platform_id"`
			Body       PlatformUpdate
		},
		) (*api.Body[PlatformOut], error) {
			q := store.New(r.Tx)
			row, err := q.GetPlatform(ctx, in.PlatformID)
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "no such platform")
			}
			if err != nil {
				return nil, err
			}
			secret := row.APIClientSecret
			switch in.Body.APIClientSecret {
			case settings.Mask:
			case "":
				secret = nil
			default:
				secret = c.d.Signer.Seal([]byte(in.Body.APIClientSecret))
			}
			row, err = q.UpdatePlatform(ctx, store.UpdatePlatformParams{
				ID: row.ID, Title: in.Body.Title, APIClientID: in.Body.APIClientID, APIClientSecret: secret,
			})
			if err != nil {
				return nil, err
			}
			return api.Reply(platformOut(row)), c.d.Audit.Record(ctx, r.Tx, r.Actor, "canvas.update", row.ID.String(),
				audit.Detail{"title": row.Title})
		})

	api.Register(a, op(http.MethodDelete, "/v1/canvas/platforms/{platform_id}", "delete_canvas_platform"), api.Require(Manage),
		func(ctx context.Context, r *api.Request, in *struct {
			PlatformID uuid.UUID `path:"platform_id"`
		},
		) (*struct{}, error) {
			q := store.New(r.Tx)
			activityIDs, err := q.ListPlatformActivityIDs(ctx, in.PlatformID)
			if err != nil {
				return nil, err
			}
			n, err := q.DeletePlatform(ctx, in.PlatformID)
			if err == nil && n == 0 {
				err = apierr.NotFound("not_found", "no such platform")
			}
			if err != nil {
				return nil, err
			}
			if len(activityIDs) > 0 {
				if _, err := c.d.Jobs.Enqueue(ctx, r.Tx, "canvas.cleanup_platform", platformCleanup{Activities: activityIDs}, jobs.Options{}); err != nil {
					return nil, err
				}
			}
			c.platformsChanged(r.Tx)
			return nil, c.d.Audit.Record(ctx, r.Tx, r.Actor, "canvas.unregister", in.PlatformID.String(), nil)
		})

	a.HandleFunc("GET /v1/canvas/register", c.register)
}

var closing = template.Must(template.New("closing").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><title>IDEKube</title></head>
<body style="font-family:sans-serif;padding:2rem">
<p>{{.}}</p>
<script>(window.opener || window.parent).postMessage({subject: "org.imsglobal.lti.close"}, "*")</script>
</body></html>`))

// register answers an LMS's dynamic registration, inside the LMS's frame:
// with the link an administrator of the platform made, it learns where the
// LMS is and sends it what the tool is.
func (c *Canvas) register(w http.ResponseWriter, r *http.Request) {
	w.Header().Del("X-Frame-Options")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	query := r.URL.Query()
	err := c.registered(r.Context(), query.Get("link"), query.Get("openid_configuration"), query.Get("registration_token"))
	message := "The platform is registered. You may close this window."
	if err != nil {
		if db.IsUniqueViolation(err) {
			message = "This LMS issuer and client ID are already registered."
			w.WriteHeader(http.StatusConflict)
		} else {
			message = "The platform could not be registered."
			if errors.Is(err, outbound.ErrNotPublic) {
				message = errNotPublic.Error()
			}
			w.WriteHeader(http.StatusBadRequest)
		}
	}
	_ = closing.Execute(w, message)
}

type openidConfiguration struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
	RegistrationEndpoint  string `json:"registration_endpoint"`
	Platform              struct {
		ProductFamilyCode string `json:"product_family_code"`
	} `json:"https://purl.imsglobal.org/spec/lti-platform-configuration"`
}

var (
	errNotPublic              = fmt.Errorf("the LMS address is not a public address: %w", outbound.ErrNotPublic)
	registerTransportOverride atomic.Pointer[http.RoundTripper]
)

// SetRegisterTransport swaps the transport used by LTI dynamic registration
// (intended for integration tests against local mock LMS servers) and returns
// a restore function. Production leaves this unset and enforces outbound.PublicOnlyControl.
func SetRegisterTransport(rt http.RoundTripper) func() {
	var next *http.RoundTripper
	if rt != nil {
		next = &rt
	}
	prev := registerTransportOverride.Swap(next)
	return func() { registerTransportOverride.Store(prev) }
}

func validatePlatformEndpoint(ctx context.Context, raw string, allowPrivate, requireResolvable bool) (*url.URL, error) {
	u, err := outbound.ValidateURL(ctx, raw, allowPrivate)
	if err != nil {
		if errors.Is(err, outbound.ErrNotPublic) {
			return nil, errNotPublic
		}
		if !requireResolvable {
			if _, isDNS := errors.AsType[*net.DNSError](err); isDNS {
				u, err = outbound.ValidateURL(ctx, raw, true)
			}
		}
		if err != nil {
			return nil, err
		}
	}
	if u.Opaque != "" || u.User != nil {
		return nil, outbound.ErrInvalidScheme
	}
	return u, nil
}

func (c *Canvas) registered(ctx context.Context, link, configuration, token string) error {
	valkeyClient := c.d.Bus.Client
	if link == "" {
		return errors.New("the registration link expired or was used; make another one")
	}
	by, err := valkeyClient.Do(ctx, valkeyClient.B().Getdel().Key(c.registrationKey(link)).Build()).ToString()
	if err != nil {
		return errors.New("the registration link expired or was used; make another one")
	}
	allowPrivate := c.allowPrivate() || registerTransportOverride.Load() != nil
	where, err := validatePlatformEndpoint(ctx, configuration, allowPrivate, true)
	if err != nil {
		if errors.Is(err, outbound.ErrNotPublic) {
			return errNotPublic
		}
		return errors.New("the LMS gave no configuration to read")
	}
	var config openidConfiguration
	if err := c.exchange(ctx, http.MethodGet, configuration, token, nil, &config); err != nil {
		return fmt.Errorf("reading the configuration of the LMS: %w", err)
	}
	// AuthorizationEndpoint is visited by the user's browser; the remaining
	// endpoints are fetched by the control plane and must be public unless opted in.
	if _, err := validatePlatformEndpoint(ctx, config.AuthorizationEndpoint, true, false); err != nil {
		return errors.New("the LMS configuration has invalid endpoints")
	}
	for _, raw := range []string{config.RegistrationEndpoint, config.TokenEndpoint, config.JWKSURI} {
		if _, err := validatePlatformEndpoint(ctx, raw, allowPrivate, true); err != nil {
			if errors.Is(err, outbound.ErrNotPublic) {
				return errNotPublic
			}
			return errors.New("the LMS configuration has invalid endpoints")
		}
	}
	login, launch, jwks := c.endpoints()
	tool := map[string]any{
		"application_type": "web", "client_name": "IDEKube",
		"grant_types":    []string{"client_credentials", "implicit"},
		"response_types": []string{"id_token"},
		"redirect_uris":  []string{launch}, "initiate_login_uri": login, "jwks_uri": jwks,
		"token_endpoint_auth_method": "private_key_jwt", "scope": "",
		"https://purl.imsglobal.org/spec/lti-tool-configuration": map[string]any{
			"domain":          strings.TrimPrefix(strings.TrimPrefix(platform.ExternalURL(c.d.Settings), "https://"), "http://"),
			"target_link_uri": launch,
			"claims":          []string{"sub", "iss", "name", "given_name", "family_name", "email"},
			// The course's id in the REST API, which teachers pick files through.
			"custom_parameters": map[string]string{"canvas_course_id": "$Canvas.course.id"},
			"messages": []map[string]any{{
				"type": "LtiDeepLinkingRequest", "target_link_uri": launch, "label": "IDEKube",
				"placements": []string{"link_selection", "assignment_selection", "editor_button"},
			}},
			"https://canvas.instructure.com/lti/privacy_level": "public",
		},
	}
	var registered struct {
		ClientID string `json:"client_id"`
	}
	if err := c.exchange(ctx, http.MethodPost, config.RegistrationEndpoint, token, tool, &registered); err != nil {
		return fmt.Errorf("registering with the LMS: %w", err)
	}
	if registered.ClientID == "" || config.Issuer == "" {
		return errors.New("the LMS answered without a client id")
	}
	title := config.Platform.ProductFamilyCode
	if title == "" {
		title = "LMS"
	}
	return db.In(ctx, c.d.Pool, func(tx *db.Tx) error {
		row, err := store.New(tx).SavePlatform(ctx, store.SavePlatformParams{
			Title: fmt.Sprintf("%s (%s)", title, where.Host), Issuer: config.Issuer, ClientID: registered.ClientID,
			BaseURL: where.Scheme + "://" + where.Host, AuthURL: config.AuthorizationEndpoint,
			TokenURL: config.TokenEndpoint, JWKSURL: config.JWKSURI,
		})
		if err != nil {
			return err
		}
		c.platformsChanged(tx)
		admin, _ := uuid.Parse(by)
		return c.d.Audit.Record(ctx, tx, nil, "canvas.register", row.ID.String(),
			audit.Detail{"title": row.Title, "issuer": row.Issuer, "link_of": admin})
	})
}

// exchange calls an endpoint of an LMS with a bearer token and reads its JSON answer.
func (c *Canvas) exchange(ctx context.Context, method, address, token string, body, into any) error {
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, address, payload)
	if err != nil {
		return errors.New("invalid LMS endpoint")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.registerHTTPClient().Do(request)
	if err != nil {
		if errors.Is(err, outbound.ErrNotPublic) {
			return errNotPublic
		}
		logging.For("canvas").WarnContext(ctx, "LMS registration request failed", "method", method, "error", err)
		return errors.New("could not reach the LMS")
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return errors.New("could not read the LMS response")
	}
	if response.StatusCode/100 != 2 {
		logging.For("canvas").WarnContext(ctx, "LMS registration endpoint returned error", "method", method, "status", response.Status)
		return errors.New("the LMS rejected the registration request")
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return errors.New("the LMS returned an invalid response")
	}
	return nil
}
