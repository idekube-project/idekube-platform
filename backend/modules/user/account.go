package user

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/core/text"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

const (
	// Marks an API token, so that it is told from an access token at a glance.
	TokenPrefix  = "idk_"
	avatarSize   = 256
	avatarMaxIn  = 4 << 20
	maxAPITokens = 50
	maxSSHKeys   = 50
)

type TokenScope string

func (TokenScope) Schema(huma.Registry) *huma.Schema { return api.Ref("TokenScope") }

var clientIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

type APIToken struct {
	ID               uuid.UUID  `json:"id"`
	Name             string     `json:"name"`
	Prefix           string     `json:"prefix"`
	Scopes           []string   `json:"scopes" doc:"Capabilities this token is limited to; empty means full access as its owner."`
	DelegatedSubject bool       `json:"delegated_subject" doc:"Whether this service token may propagate X-Idekube-Subject and X-Idekube-Group headers."`
	ClientID         string     `json:"client_id" doc:"Client identifier bound to a delegated service token."`
	ExpiresAt        *time.Time `json:"expires_at"`
	LastUsedAt       *time.Time `json:"last_used_at"`
	CreatedAt        time.Time  `json:"created_at"`
}

type APITokenCreate struct {
	Name             string       `json:"name" minLength:"1" maxLength:"128"`
	Scopes           []TokenScope `json:"scopes,omitempty" required:"false" maxItems:"64" doc:"Capabilities this token is limited to; empty grants full access as the caller."`
	DelegatedSubject bool         `json:"delegated_subject,omitempty" required:"false" doc:"Allow this service token to propagate X-Idekube-Subject and X-Idekube-Group headers; requires user:write."`
	ClientID         string       `json:"client_id,omitempty" required:"false" maxLength:"64" pattern:"^([A-Za-z0-9][A-Za-z0-9._-]{0,63})?$" doc:"Client identifier bound to a delegated service token."`
	ExpiresInDays    *int         `json:"expires_in_days,omitempty" nullable:"true" minimum:"1" maximum:"3650" doc:"Days until it expires; null never expires."`
}

type APITokenCreated struct {
	APIToken
	Token string `json:"token" doc:"Shown once; only its digest is stored."`
}

func tokenOut(t store.ApiToken) APIToken {
	scopes := t.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	return APIToken{
		ID: t.ID, Name: t.Name, Prefix: t.Prefix, Scopes: scopes,
		DelegatedSubject: t.DelegatedSubject, ClientID: t.ClientID,
		ExpiresAt: t.ExpiresAt, LastUsedAt: t.LastUsedAt, CreatedAt: t.CreatedAt,
	}
}

// ValidateScopes checks and normalizes requested token scopes against what actor may grant.
func ValidateScopes(actor *authz.Principal, requested []TokenScope) ([]string, error) {
	if len(requested) == 0 {
		return []string{}, nil
	}
	names := make([]string, len(requested))
	for i, s := range requested {
		names[i] = string(s)
	}
	names = distinct(names)
	for _, s := range names {
		switch {
		case authz.IsDomainScope(s):
		case authz.Known(s) && s != authz.All:
			if actor != nil && !actor.Can(s) {
				return nil, apierr.Forbidden("forbidden", "permission '%s' is beyond your own permissions", s)
			}
		default:
			return nil, apierr.Invalid("unknown token scope %q", s)
		}
	}
	return names, nil
}

// IssueToken creates a personal API token for actor after validating its scopes and quota.
func (u *Users) IssueToken(ctx context.Context, tx *db.Tx, actor *authz.Principal, in APITokenCreate) (APITokenCreated, error) {
	scopes, err := ValidateScopes(actor, in.Scopes)
	if err != nil {
		return APITokenCreated{}, err
	}
	clientID := strings.TrimSpace(in.ClientID)
	if (in.DelegatedSubject || clientID != "") && !actor.Can(Write) {
		return APITokenCreated{}, apierr.Forbidden("forbidden", "only administrators may issue delegated service tokens")
	}
	if clientID != "" && !clientIDRE.MatchString(clientID) {
		return APITokenCreated{}, apierr.Invalid("client_id must start with a letter or digit and use only letters, digits, ., _, -")
	}
	if !in.DelegatedSubject {
		clientID = ""
	}
	if _, err := Get(ctx, tx, actor.ID, true); err != nil {
		return APITokenCreated{}, err
	}
	q := store.New(tx)
	existing, err := q.ListAPITokens(ctx, actor.ID)
	if err != nil {
		return APITokenCreated{}, err
	}
	if len(existing) >= maxAPITokens {
		return APITokenCreated{}, apierr.Conflict("too_many_tokens", "delete a token first; at most %d are kept", maxAPITokens)
	}
	token := TokenPrefix + security.Token(32)
	var expires *time.Time
	if in.ExpiresInDays != nil {
		at := time.Now().AddDate(0, 0, *in.ExpiresInDays)
		expires = &at
	}
	row, err := q.CreateAPIToken(ctx, store.CreateAPITokenParams{
		UserID: actor.ID, Name: in.Name, TokenHash: security.Digest(token), Prefix: token[:12],
		Scopes: scopes, ExpiresAt: expires,
		DelegatedSubject: in.DelegatedSubject, ClientID: clientID,
	})
	if err != nil {
		return APITokenCreated{}, err
	}
	detail := audit.Detail{"name": row.Name}
	if len(scopes) > 0 {
		detail["scopes"] = scopes
	}
	if row.DelegatedSubject {
		detail["delegated_subject"] = true
		if row.ClientID != "" {
			detail["client_id"] = row.ClientID
		}
	}
	if err := u.d.Audit.Record(ctx, tx, actor, "user.token_create", actor.ID.String(), detail); err != nil {
		return APITokenCreated{}, err
	}
	return APITokenCreated{APIToken: tokenOut(row), Token: token}, nil
}

type SSHKey struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	PublicKey   string    `json:"public_key"`
	Fingerprint string    `json:"fingerprint"`
	CreatedAt   time.Time `json:"created_at"`
}

type SSHKeyCreate struct {
	Name      string `json:"name" required:"false" maxLength:"128"`
	PublicKey string `json:"public_key" minLength:"1" maxLength:"16384"`
}

func keyOut(k store.SshKey) SSHKey {
	return SSHKey{ID: k.ID, Name: k.Name, PublicKey: k.PublicKey, Fingerprint: k.Fingerprint, CreatedAt: k.CreatedAt}
}

// AuthorizedKeys is the authorized_keys file of an account, one key per line.
func AuthorizedKeys(ctx context.Context, tx db.DBTX, userID uuid.UUID) (string, error) {
	keys, err := store.New(tx).ListSSHKeys(ctx, userID)
	var file strings.Builder
	for _, key := range keys {
		file.WriteString(key.PublicKey + "\n")
	}
	return file.String(), err
}

// ParseSSHKey validates and canonicalizes a single OpenSSH authorized_keys line
// without options or trailing data, enforcing modern key types and RSA >= 2048 bits.
func ParseSSHKey(line string) (key, fingerprint, comment string, err error) {
	parsed, comment, options, rest, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(line)))
	if err != nil || len(options) > 0 || len(bytes.TrimSpace(rest)) > 0 {
		return "", "", "", apierr.Invalid("not a single OpenSSH public key without options")
	}
	switch parsed.Type() {
	case ssh.KeyAlgoED25519, ssh.KeyAlgoSKED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521,
		ssh.KeyAlgoSKECDSA256:
	case ssh.KeyAlgoRSA:
		if key, ok := parsed.(ssh.CryptoPublicKey).CryptoPublicKey().(*rsa.PublicKey); !ok || key.N.BitLen() < 2048 {
			return "", "", "", apierr.Invalid("RSA keys need at least 2048 bits")
		}
	default:
		return "", "", "", apierr.Invalid("key type %s is not accepted", parsed.Type())
	}
	key = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(parsed)))
	return key, ssh.FingerprintSHA256(parsed), comment, nil
}

// avatar re-encodes an uploaded image as a square PNG of at most avatarSize
// pixels, which also drops whatever metadata it carried.
func avatar(raw []byte) ([]byte, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, apierr.Invalid("not a PNG, JPEG, GIF or WebP image")
	}
	if config.Width*config.Height > 40_000_000 {
		return nil, apierr.Invalid("the image is too large")
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, apierr.Invalid("not a PNG, JPEG, GIF or WebP image")
	}
	b := img.Bounds()
	side := min(b.Dx(), b.Dy())
	square := image.Rect(0, 0, side, side).Add(image.Pt(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2))
	size := min(side, avatarSize)
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.CatmullRom.Scale(out, out.Bounds(), img, square, draw.Src, nil)
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// AvatarURL is where an account's avatar is served; nil when it has none.
// The version makes the URL change with the image, so it can be cached forever.
func AvatarURL(s *settings.Store, u store.User) *string {
	if u.AvatarVersion == 0 {
		return nil
	}
	url := platform.AssetURL(s, fmt.Sprintf("/v1/users/%s/avatar?v=%d", u.ID, u.AvatarVersion))
	return &url
}

type avatarIn struct {
	ContentType string `header:"Content-Type"`
	RawBody     []byte `contentType:"image/png,image/jpeg,image/gif,image/webp" maxLength:"4194304"`
}

type avatarGetIn struct {
	UserPath
	Version     string `query:"v" doc:"Avatar version from the user response; matching values receive immutable caching."`
	IfNoneMatch string `header:"If-None-Match"`
}

func buildAvatarResponse(data []byte, avatarVersion int32, version, ifNoneMatch string) *platform.PublicAsset {
	sum := sha256.Sum256(data)
	immutable := avatarVersion > 0 && version == strconv.Itoa(int(avatarVersion))
	asset := platform.NewPublicAsset("image/png", data, hex.EncodeToString(sum[:]), immutable, ifNoneMatch)
	return &asset
}

type SessionPath struct {
	SessionID string `path:"session_id"`
}

type TokenPath struct {
	TokenID uuid.UUID `path:"token_id"`
}

type KeyPath struct {
	KeyID uuid.UUID `path:"key_id"`
}

func (u *Users) accountRoutes(a *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "account") }

	api.Register(a, op(http.MethodGet, "/v1/users/me/sessions", "list_my_sessions"), api.Authenticated,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]Session], error) {
			sessions, err := u.Sessions().List(ctx, r.Actor.ID, r.Actor.Session)
			return api.Reply(sessions), err
		})

	api.Register(a, op(http.MethodDelete, "/v1/users/me/sessions/{session_id}", "revoke_my_session"), api.Personal,
		func(ctx context.Context, r *api.Request, in *SessionPath) (*struct{}, error) {
			if r.Actor.Session == "" {
				return nil, apierr.Forbidden("reauth_required", "sign in to end sessions; an API token cannot")
			}
			found, err := u.Sessions().Revoke(ctx, r.Actor.ID, in.SessionID)
			if err != nil {
				return nil, err
			}
			if !found {
				return nil, apierr.NotFound("not_found", "session not found")
			}
			return nil, u.d.Audit.Record(ctx, r.Tx, r.Actor, "user.sessions_revoke", r.Actor.ID.String(), audit.Detail{"single": true})
		})

	others := op(http.MethodDelete, "/v1/users/me/sessions", "revoke_my_other_sessions")
	others.Description = "Sign out everywhere but here."
	api.Register(a, others, api.Personal,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*struct{}, error) {
			if r.Actor.Session == "" {
				return nil, apierr.Forbidden("reauth_required", "sign in to end sessions; an API token cannot")
			}
			if err := u.Sessions().RevokeAll(ctx, r.Actor.ID, r.Actor.Session); err != nil {
				return nil, err
			}
			return nil, u.d.Audit.Record(ctx, r.Tx, r.Actor, "user.sessions_revoke", r.Actor.ID.String(), nil)
		})

	revokeAll := op(http.MethodDelete, "/v1/users/{user_id}/sessions", "revoke_user_sessions")
	revokeAll.Description = "Sign an account out everywhere."
	api.Register(a, revokeAll, api.Require(Write),
		func(ctx context.Context, r *api.Request, in *UserPath) (*struct{}, error) {
			user, err := Get(ctx, r.Tx, in.UserID, true)
			if err != nil {
				return nil, err
			}
			if err := MustManage(ctx, r.Tx, r.Actor, user); err != nil {
				return nil, err
			}
			if _, err := store.New(r.Tx).SignOut(ctx, user.ID); err != nil {
				return nil, err
			}
			u.notifyAuthz(r.Tx, user.ID)
			if err := u.Sessions().RevokeAll(ctx, user.ID, ""); err != nil {
				return nil, err
			}
			return nil, u.d.Audit.Record(ctx, r.Tx, r.Actor, "user.sessions_revoke", user.ID.String(),
				audit.Detail{"username": user.Username})
		})

	api.Register(a, op(http.MethodGet, "/v1/users/me/tokens", "list_my_tokens"), api.Authenticated,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]APIToken], error) {
			rows, err := store.New(r.Tx).ListAPITokens(ctx, r.Actor.ID)
			if err != nil {
				return nil, err
			}
			ids := make([]uuid.UUID, len(rows))
			for i, row := range rows {
				ids[i] = row.ID
			}
			buffered := u.bufferedTokenUsage(ctx, ids)
			out := make([]APIToken, len(rows))
			for i, row := range rows {
				item := tokenOut(row)
				if usedAt, ok := buffered[row.ID]; ok && (item.LastUsedAt == nil || usedAt.After(*item.LastUsedAt)) {
					t := usedAt
					item.LastUsedAt = &t
				}
				out[i] = item
			}
			return api.Reply(out), nil
		})

	api.Register(a, api.Created(op(http.MethodPost, "/v1/users/me/tokens", "create_my_token")), api.Personal,
		func(ctx context.Context, r *api.Request, in *struct{ Body APITokenCreate }) (*api.Body[APITokenCreated], error) {
			if err := u.Confirmed(ctx, r.Actor); err != nil {
				return nil, err
			}
			created, err := u.IssueToken(ctx, r.Tx, r.Actor, in.Body)
			return api.Reply(created), err
		})

	api.Register(a, op(http.MethodDelete, "/v1/users/me/tokens/{token_id}", "delete_my_token"), api.Personal,
		func(ctx context.Context, r *api.Request, in *TokenPath) (*struct{}, error) {
			n, err := store.New(r.Tx).DeleteAPIToken(ctx, store.DeleteAPITokenParams{ID: in.TokenID, UserID: r.Actor.ID})
			if err == nil && n == 0 {
				return nil, apierr.NotFound("not_found", "token not found")
			}
			if err != nil {
				return nil, err
			}
			u.notifyAuthz(r.Tx, r.Actor.ID)
			return nil, u.d.Audit.Record(ctx, r.Tx, r.Actor, "user.token_delete", r.Actor.ID.String(), nil)
		})

	api.Register(a, op(http.MethodGet, "/v1/users/me/ssh-keys", "list_my_ssh_keys"), api.Authenticated,
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[[]SSHKey], error) {
			rows, err := store.New(r.Tx).ListSSHKeys(ctx, r.Actor.ID)
			out := make([]SSHKey, len(rows))
			for i, row := range rows {
				out[i] = keyOut(row)
			}
			return api.Reply(out), err
		})

	api.Register(a, api.Created(op(http.MethodPost, "/v1/users/me/ssh-keys", "add_my_ssh_key")), api.Personal,
		func(ctx context.Context, r *api.Request, in *struct{ Body SSHKeyCreate }) (*api.Body[SSHKey], error) {
			if err := u.Confirmed(ctx, r.Actor); err != nil {
				return nil, err
			}
			key, fingerprint, comment, err := ParseSSHKey(in.Body.PublicKey)
			if err != nil {
				return nil, err
			}
			if _, err := Get(ctx, r.Tx, r.Actor.ID, true); err != nil {
				return nil, err
			}
			existing, err := store.New(r.Tx).ListSSHKeys(ctx, r.Actor.ID)
			if err != nil {
				return nil, err
			}
			if len(existing) >= maxSSHKeys {
				return nil, apierr.Conflict("too_many_keys", "delete a key first; at most %d are kept", maxSSHKeys)
			}
			name := strings.TrimSpace(in.Body.Name)
			if name == "" {
				name = text.Clip(cmp.Or(comment, fingerprint), 128)
			}
			var row store.SshKey
			err = r.Tx.Nested(ctx, func(tx *db.Tx) (err error) {
				row, err = store.New(tx).CreateSSHKey(ctx, store.CreateSSHKeyParams{
					UserID: r.Actor.ID, Name: name, PublicKey: key, Fingerprint: fingerprint,
				})
				return err
			})
			if db.IsUniqueViolation(err) {
				return nil, apierr.Conflict("ssh_key_exists", "this key is already added")
			}
			if err != nil {
				return nil, err
			}
			err = u.d.Audit.Record(ctx, r.Tx, r.Actor, "user.ssh_key_add", r.Actor.ID.String(),
				audit.Detail{"fingerprint": fingerprint})
			return api.Reply(keyOut(row)), err
		})

	api.Register(a, op(http.MethodDelete, "/v1/users/me/ssh-keys/{key_id}", "delete_my_ssh_key"), api.Personal,
		func(ctx context.Context, r *api.Request, in *KeyPath) (*struct{}, error) {
			n, err := store.New(r.Tx).DeleteSSHKey(ctx, store.DeleteSSHKeyParams{ID: in.KeyID, UserID: r.Actor.ID})
			if err == nil && n == 0 {
				return nil, apierr.NotFound("not_found", "key not found")
			}
			if err != nil {
				return nil, err
			}
			return nil, u.d.Audit.Record(ctx, r.Tx, r.Actor, "user.ssh_key_delete", r.Actor.ID.String(), nil)
		})

	upload := op(http.MethodPut, "/v1/users/me/avatar", "set_my_avatar")
	upload.Description = "Upload a PNG, JPEG, GIF or WebP image of at most 4 MiB; it is cropped to a square and stored as a PNG of at most 256 pixels."
	api.Register(a, upload, api.Personal.WithScope("account:write"),
		func(ctx context.Context, r *api.Request, in *avatarIn) (*api.Body[Me], error) {
			if len(in.RawBody) > avatarMaxIn {
				return nil, apierr.Invalid("the image is larger than 4 MiB")
			}
			image, err := avatar(in.RawBody)
			if err != nil {
				return nil, err
			}
			return u.setAvatar(ctx, r, image)
		})

	api.Register(a, op(http.MethodDelete, "/v1/users/me/avatar", "delete_my_avatar"), api.Personal.WithScope("account:write"),
		func(ctx context.Context, r *api.Request, _ *struct{}) (*api.Body[Me], error) {
			return u.setAvatar(ctx, r, nil)
		})

	get := op(http.MethodGet, "/v1/users/{user_id}/avatar", "get_avatar")
	get.Description = "An account's avatar. Public, so that it can be an image source; versioned requests (?v=<version>) are cached immutably and support ETag/304 and cross-origin CDN delivery."
	api.Register(a, get, api.Public,
		func(ctx context.Context, r *api.Request, in *avatarGetIn) (*platform.PublicAsset, error) {
			row, err := store.New(r.Tx).GetAvatar(ctx, in.UserID)
			if db.IsNotFound(err) {
				return nil, apierr.NotFound("not_found", "no avatar")
			}
			if err != nil {
				return nil, err
			}
			return buildAvatarResponse(row.Image, row.AvatarVersion, in.Version, in.IfNoneMatch), nil
		})
}

func (u *Users) setAvatar(ctx context.Context, r *api.Request, image []byte) (*api.Body[Me], error) {
	q := store.New(r.Tx)
	user, err := Get(ctx, r.Tx, r.Actor.ID, true)
	if err != nil {
		return nil, err
	}
	if image == nil {
		err = q.DeleteAvatar(ctx, user.ID)
	} else {
		err = q.SetAvatar(ctx, store.SetAvatarParams{UserID: user.ID, Image: image})
	}
	if err != nil {
		return nil, err
	}
	if user.AvatarVersion, err = q.BumpAvatar(ctx, store.BumpAvatarParams{ID: user.ID, Present: image != nil}); err != nil {
		return nil, err
	}
	return u.me(ctx, r.Tx, r.Actor, user)
}
