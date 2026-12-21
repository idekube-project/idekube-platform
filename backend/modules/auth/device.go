package auth

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/guard"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	authstore "github.com/idekube-project/idekube-platform/backend/modules/auth/store"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
)

// DeviceStatus is the explicit lifecycle state of a device_authorizations row.
type DeviceStatus string

const (
	DevicePending  DeviceStatus = "pending"
	DeviceApproved DeviceStatus = "approved"
	DeviceDenied   DeviceStatus = "denied"
	DeviceConsumed DeviceStatus = "consumed"
)

const (
	deviceTTL          = 600
	deviceOutcomeTTL   = 120
	devicePollInterval = 3
	deviceAlphabet     = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

type DeviceStart struct {
	Name          string            `json:"name" minLength:"1" maxLength:"128" doc:"Name given to the API token once approved."`
	Scopes        []user.TokenScope `json:"scopes,omitempty" required:"false" maxItems:"64" doc:"Scopes requested for the token; empty asks for full access."`
	ExpiresInDays *int              `json:"expires_in_days,omitempty" nullable:"true" minimum:"1" maximum:"3650" doc:"Requested lifetime of the token in days; null never expires."`
	Captcha       string            `json:"captcha,omitempty" doc:"A human verification token, when required."`
}

type DeviceChallenge struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in" doc:"Lifetime of the device code in seconds."`
	Interval                int    `json:"interval" doc:"Seconds to wait between polling attempts."`
}

type DevicePrompt struct {
	UserCode      string    `json:"user_code"`
	Name          string    `json:"name"`
	Scopes        []string  `json:"scopes"`
	ExpiresInDays *int      `json:"expires_in_days"`
	ClientIP      string    `json:"client_ip"`
	ExpiresAt     time.Time `json:"expires_at"`
}

type DeviceApprove struct {
	Name          *string            `json:"name,omitempty" nullable:"true" minLength:"1" maxLength:"128"`
	Scopes        *[]user.TokenScope `json:"scopes,omitempty" nullable:"true" maxItems:"64"`
	ExpiresInDays api.Nullable[int]  `json:"expires_in_days,omitzero" minimum:"1" maximum:"3650"`
}

type DeviceTokenRequest struct {
	DeviceCode string `json:"device_code" minLength:"1" maxLength:"256"`
}

type DeviceCodePath struct {
	UserCode string `path:"user_code"`
}

func generateUserCode() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	var out [9]byte
	for i := range 8 {
		ch := deviceAlphabet[int(b[i])%len(deviceAlphabet)]
		if i < 4 {
			out[i] = ch
		} else {
			out[i+1] = ch
		}
	}
	out[4] = '-'
	return string(out[:])
}

func normalizeUserCode(raw string) string {
	clean := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(raw), "-", ""))
	clean = strings.ReplaceAll(clean, " ", "")
	if len(clean) != 8 {
		return ""
	}
	return clean[:4] + "-" + clean[4:]
}

func toInt32Ptr(v *int) *int32 {
	if v == nil {
		return nil
	}
	n := int32(*v)
	return &n
}

func toIntPtr(v *int32) *int {
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

var errDeviceCodeInvalid = apierr.NotFound("device_code_invalid", "the device code is invalid, expired or already used")

func (a *Auth) deviceRoutes(r *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "auth") }

	start := op(http.MethodPost, "/v1/auth/device", "start_device_auth")
	start.Description = "Start a browser-assisted sign-in for a command-line or headless client."
	api.Register(r, start, api.Public,
		func(ctx context.Context, req *api.Request, in *struct{ Body DeviceStart }) (*api.Body[DeviceChallenge], error) {
			if guard.Section.Of(a.d.Settings).Captcha.EffectiveMode() == "always" {
				if err := a.d.Guard.Challenge(ctx, in.Body.Captcha, api.ClientIP(ctx), "device"); err != nil {
					return nil, err
				}
			}
			scopes, err := user.ValidateScopes(nil, in.Body.Scopes)
			if err != nil {
				return nil, err
			}
			deviceCode := security.Token(32)
			digest := security.Digest(deviceCode)
			expiresAt := time.Now().UTC().Add(deviceTTL * time.Second)
			name := strings.TrimSpace(in.Body.Name)
			clientIP := api.ClientIP(ctx)
			days := toInt32Ptr(in.Body.ExpiresInDays)

			var userCode string
			for range 8 {
				candidate := generateUserCode()
				err := req.Tx.Nested(ctx, func(sp *db.Tx) error {
					return authstore.New(sp).CreateDeviceAuthorization(ctx, authstore.CreateDeviceAuthorizationParams{
						Digest:        digest,
						UserCode:      candidate,
						Name:          name,
						Scopes:        scopes,
						ExpiresInDays: days,
						ClientIP:      clientIP,
						ExpiresAt:     expiresAt,
					})
				})
				if err == nil {
					userCode = candidate
					break
				}
				if !db.IsUniqueViolation(err) {
					return nil, err
				}
			}
			if userCode == "" {
				return nil, apierr.Conflict("conflict", "could not allocate a device code; try again")
			}
			base := strings.TrimRight(platform.Section.Of(a.d.Settings).ExternalURL, "/")
			verifyURI := base + "/device"
			return api.Reply(DeviceChallenge{
				DeviceCode:              deviceCode,
				UserCode:                userCode,
				VerificationURI:         verifyURI,
				VerificationURIComplete: verifyURI + "?code=" + userCode,
				ExpiresIn:               deviceTTL,
				Interval:                devicePollInterval,
			}), nil
		})

	inspect := op(http.MethodGet, "/v1/auth/device/{user_code}", "get_device_auth")
	inspect.Description = "Inspect a pending device sign-in request before approving or denying it."
	api.Register(r, inspect, api.Personal,
		func(ctx context.Context, req *api.Request, in *DeviceCodePath) (*api.Body[DevicePrompt], error) {
			if req.Actor.Session == "" {
				return nil, apierr.Forbidden("forbidden", "sign in to inspect device authorizations; an API token cannot")
			}
			attempts := a.d.Guard.Attempt("device:"+req.Actor.ID.String(), api.ClientIP(ctx))
			verdict, err := attempts.Take(ctx)
			if err != nil {
				return nil, err
			}
			if verdict.Busy {
				return nil, verdict.Refuse()
			}
			norm := normalizeUserCode(in.UserCode)
			if norm == "" {
				_ = attempts.Failed(ctx)
				return nil, errDeviceCodeInvalid
			}
			rec, err := authstore.New(req.Tx).GetPendingDeviceByUserCode(ctx, norm)
			if db.IsNotFound(err) {
				_ = attempts.Failed(ctx)
				return nil, errDeviceCodeInvalid
			}
			if err != nil {
				return nil, err
			}
			_ = attempts.Succeeded(ctx)
			scopes := rec.Scopes
			if scopes == nil {
				scopes = []string{}
			}
			return api.Reply(DevicePrompt{
				UserCode:      rec.UserCode,
				Name:          rec.Name,
				Scopes:        scopes,
				ExpiresInDays: toIntPtr(rec.ExpiresInDays),
				ClientIP:      rec.ClientIP,
				ExpiresAt:     rec.ExpiresAt,
			}), nil
		})

	approve := op(http.MethodPost, "/v1/auth/device/{user_code}/approve", "approve_device_auth")
	approve.Description = "Approve a pending device sign-in after confirming who you are, issuing an API token to the waiting client."
	api.Register(r, approve, api.Personal,
		func(ctx context.Context, req *api.Request, in *struct {
			DeviceCodePath
			Body DeviceApprove
		},
		) (*api.Body[user.APIToken], error) {
			if err := a.users.Confirmed(ctx, req.Actor); err != nil {
				return nil, err
			}
			attempts := a.d.Guard.Attempt("device:"+req.Actor.ID.String(), api.ClientIP(ctx))
			verdict, err := attempts.Take(ctx)
			if err != nil {
				return nil, err
			}
			if verdict.Busy {
				return nil, verdict.Refuse()
			}
			norm := normalizeUserCode(in.UserCode)
			if norm == "" {
				_ = attempts.Failed(ctx)
				return nil, errDeviceCodeInvalid
			}
			// Row-level FOR UPDATE serializes concurrent approvals and denials
			// until req.Tx commits or rolls back.
			q := authstore.New(req.Tx)
			rec, err := q.LockPendingDeviceByUserCode(ctx, norm)
			if db.IsNotFound(err) {
				_ = attempts.Failed(ctx)
				return nil, errDeviceCodeInvalid
			}
			if err != nil {
				return nil, err
			}
			_ = attempts.Succeeded(ctx)

			name := rec.Name
			if in.Body.Name != nil {
				name = strings.TrimSpace(*in.Body.Name)
			}
			rawScopes := make([]user.TokenScope, len(rec.Scopes))
			for i, s := range rec.Scopes {
				rawScopes[i] = user.TokenScope(s)
			}
			if in.Body.Scopes != nil {
				rawScopes = *in.Body.Scopes
			}
			days := toIntPtr(rec.ExpiresInDays)
			if in.Body.ExpiresInDays.Set {
				days = in.Body.ExpiresInDays.Ptr()
			}

			issued, err := a.users.IssueToken(ctx, req.Tx, req.Actor, user.APITokenCreate{
				Name: name, Scopes: rawScopes, ExpiresInDays: days,
			})
			if err != nil {
				return nil, err
			}
			rawOutcome, err := json.Marshal(issued)
			if err != nil {
				return nil, err
			}
			approved, err := q.ApproveDeviceAuthorization(ctx, authstore.ApproveDeviceAuthorizationParams{
				Digest:        rec.Digest,
				SealedOutcome: a.d.Signer.Seal(rawOutcome),
				OutcomeTtlS:   deviceOutcomeTTL,
			})
			if err != nil {
				return nil, err
			}
			if approved == 0 {
				return nil, errDeviceCodeInvalid
			}
			if err := a.d.Audit.Record(ctx, req.Tx, req.Actor, "auth.device_authorize", req.Actor.ID.String(), audit.Detail{
				"name": issued.Name, "prefix": issued.Prefix, "client_ip": rec.ClientIP,
			}); err != nil {
				return nil, err
			}
			return api.Reply(issued.APIToken), nil
		})

	deny := op(http.MethodPost, "/v1/auth/device/{user_code}/deny", "deny_device_auth")
	deny.Description = "Deny a pending device sign-in request."
	api.Register(r, deny, api.Personal,
		func(ctx context.Context, req *api.Request, in *DeviceCodePath) (*struct{}, error) {
			if req.Actor.Session == "" {
				return nil, apierr.Forbidden("forbidden", "sign in to deny device authorizations; an API token cannot")
			}
			attempts := a.d.Guard.Attempt("device:"+req.Actor.ID.String(), api.ClientIP(ctx))
			verdict, err := attempts.Take(ctx)
			if err != nil {
				return nil, err
			}
			if verdict.Busy {
				return nil, verdict.Refuse()
			}
			norm := normalizeUserCode(in.UserCode)
			if norm == "" {
				_ = attempts.Failed(ctx)
				return nil, errDeviceCodeInvalid
			}
			if _, err := user.Get(ctx, req.Tx, req.Actor.ID, false); err != nil {
				return nil, err
			}
			_, err = authstore.New(req.Tx).DenyDeviceAuthorization(ctx, authstore.DenyDeviceAuthorizationParams{
				UserCode:    norm,
				OutcomeTtlS: deviceOutcomeTTL,
			})
			if db.IsNotFound(err) {
				_ = attempts.Failed(ctx)
				return nil, errDeviceCodeInvalid
			}
			if err == nil {
				_ = attempts.Succeeded(ctx)
			}
			return nil, err
		})

	poll := op(http.MethodPost, "/v1/auth/device/token", "poll_device_token")
	poll.Description = "Poll for the API token issued once the user approves the device sign-in."
	api.Register(r, poll, api.Public,
		func(ctx context.Context, req *api.Request, in *struct{ Body DeviceTokenRequest }) (*api.Body[user.APITokenCreated], error) {
			digest := security.Digest(in.Body.DeviceCode)
			q := authstore.New(req.Tx)
			rec, err := q.LockDeviceByDigest(ctx, digest)
			if db.IsNotFound(err) {
				return nil, apierr.BadRequest("device_code_invalid", "invalid or expired device code")
			}
			if err != nil {
				return nil, err
			}
			if time.Now().After(rec.ExpiresAt) {
				return nil, apierr.BadRequest("device_code_invalid", "invalid or expired device code")
			}
			switch DeviceStatus(rec.Status) {
			case DeviceApproved:
				plain, err := a.d.Signer.Open(rec.SealedOutcome)
				if err != nil {
					return nil, err
				}
				var issued user.APITokenCreated
				if err := json.Unmarshal(plain, &issued); err != nil {
					return nil, err
				}
				consumed, err := q.ConsumeDeviceAuthorization(ctx, digest)
				if err != nil {
					return nil, err
				}
				if consumed == 0 {
					return nil, apierr.BadRequest("device_code_invalid", "invalid or expired device code")
				}
				return api.Reply(issued), nil
			case DeviceDenied:
				return nil, apierr.Forbidden("device_denied", "the sign-in request was denied")
			case DevicePending:
				return nil, apierr.BadRequest("authorization_pending", "waiting for approval in the browser")
			default:
				return nil, apierr.BadRequest("device_code_invalid", "invalid or expired device code")
			}
		})
}
