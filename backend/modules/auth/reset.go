package auth

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/valkey-io/valkey-go"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/guard"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	authstore "github.com/idekube-project/idekube-platform/backend/modules/auth/store"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

// A local account that forgot its password is sent a link to set another,
// at its email address: whoever reads it is taken for its owner. The link
// holds a token whose digest is stored in PostgreSQL for half an hour and
// consumed inside the same transaction as the password update, with the
// account's credentials version so that a password changed since makes it
// void. Accounts of a provider have no password to forget.

const (
	resetKind = "auth.password_reset"
	resetTTL  = 30 * time.Minute
	// An account is sent one link a minute at most, however often it is asked.
	resetEvery = time.Minute
)

type Forgotten struct {
	Login   string `json:"login" minLength:"1" maxLength:"254" doc:"The account's username or its email address."`
	Captcha string `json:"captcha,omitempty" required:"false" doc:"A human verification token, when sign-in always asks for one."`
}

type PasswordReset struct {
	Token    string `json:"token" minLength:"1" maxLength:"128" doc:"From the link sent by email."`
	Password string `json:"password" minLength:"8" maxLength:"256"`
}

// resetting is what a token stands for.
type resetting struct {
	User    uuid.UUID `json:"user"`
	Version int64     `json:"version"`
}

func (a *Auth) resetKey(token string) string {
	return a.d.Bus.Key("password-reset", hex.EncodeToString(security.Digest(token)))
}

// resets tells whether someone may be sent a link: only by email, with
// the platform's address to link to, and only where passwords sign in.
func (a *Auth) resets() bool {
	return Section.Of(a.d.Settings).PasswordLogin && a.d.Notices.Mailed(resetKind) &&
		platform.ExternalURL(a.d.Settings) != ""
}

// forgot sends each local account the login names a link to set a new
// password. It says nothing of whether there is one.
func (a *Auth) forgot(ctx context.Context, tx *db.Tx, in Forgotten) error {
	if !a.resets() {
		return apierr.New(http.StatusUnprocessableEntity, "password_reset_off", "passwords are not reset by email here: ask an administrator")
	}
	if guard.Section.Of(a.d.Settings).Captcha.EffectiveMode() == "always" {
		if err := a.d.Guard.Challenge(ctx, in.Captcha, api.ClientIP(ctx), "forgot"); err != nil {
			return err
		}
	}
	login := strings.TrimSpace(in.Login)
	var accounts []store.User
	if strings.Contains(login, "@") {
		found, err := user.LocalByEmail(ctx, tx, login)
		if err != nil {
			return err
		}
		accounts = found
	}
	if named, err := user.ByUsername(ctx, tx, login); err != nil {
		return err
	} else if named != nil && named.Source == user.Local && named.Status == "active" {
		accounts = append(accounts, *named)
	}
	c := a.d.Bus.Client
	for _, u := range accounts {
		if u.Email == nil {
			continue
		}
		// One link a minute, the first: the others would only be noise.
		err := c.Do(ctx, c.B().Set().Key(a.d.Bus.Key("password-reset", "sent", u.ID.String())).Value("1").
			Nx().Ex(resetEvery).Build()).Error()
		if valkey.IsValkeyNil(err) {
			continue
		}
		if err != nil {
			return err
		}
		token := security.Token(32)
		if err := authstore.New(tx).CreatePasswordResetToken(ctx, authstore.CreatePasswordResetTokenParams{
			Digest:             security.Digest(token),
			UserID:             u.ID,
			CredentialsVersion: u.CredentialsVersion,
			ExpiresAt:          time.Now().UTC().Add(resetTTL),
		}); err != nil {
			return err
		}
		sealed := base64.RawURLEncoding.EncodeToString(a.d.Signer.Seal([]byte(token)))
		if err := a.d.Events.Publish(ctx, tx, events.Event{
			ID: "auth.password_reset:" + uuid.NewString(), Type: resetKind, Target: u.ID.String(),
			Detail: map[string]any{
				"address":      *u.Email,
				"token_sealed": sealed,
				"locale":       u.Locale,
				"username":     u.Username,
			},
		}); err != nil {
			return err
		}
	}
	return nil
}

// reset sets the password of the account a link was sent to, consuming the
// token atomically inside the same database transaction as the password update.
func (a *Auth) reset(ctx context.Context, tx *db.Tx, in PasswordReset) error {
	var r resetting
	var legacyKey string
	rec, err := authstore.New(tx).ConsumePasswordResetToken(ctx, security.Digest(in.Token))
	switch {
	case err == nil:
		r = resetting{User: rec.UserID, Version: rec.CredentialsVersion}
	case db.IsNotFound(err):
		if a.d.Bus == nil {
			return apierr.BadRequest("reset_link_invalid", "the link is no longer valid: ask for another")
		}
		// Rolling-upgrade fallback: read without deleting before commit so a
		// failed password update or rollback does not burn an in-flight token.
		key := a.resetKey(in.Token)
		raw, verr := a.d.Bus.Client.Do(ctx, a.d.Bus.Client.B().Get().Key(key).Build()).ToString()
		if valkey.IsValkeyNil(verr) {
			return apierr.BadRequest("reset_link_invalid", "the link is no longer valid: ask for another")
		}
		if verr != nil {
			return verr
		}
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return err
		}
		legacyKey = key
	default:
		return err
	}
	u, err := a.users.Reset(ctx, tx, r.User, r.Version, in.Password)
	if err != nil {
		return err
	}
	if err := a.d.Audit.Record(ctx, tx, nil, "user.password_reset", u.ID.String(), audit.Detail{"username": u.Username}); err != nil {
		return err
	}
	tx.OnCommit(func(ctx context.Context) {
		if legacyKey != "" && a.d.Bus != nil {
			_ = a.d.Bus.Client.Do(ctx, a.d.Bus.Client.B().Del().Key(legacyKey).Build()).Error()
		}
		// Who proved they read the account's email is let guess again.
		if a.d.Guard != nil {
			if err := a.d.Guard.Forgive(ctx, u.Username); err != nil {
				slog.ErrorContext(ctx, "forgiving sign-in failures after password reset failed", "logger", "auth", "error", err)
			}
		}
	})
	return nil
}

// resetNotice sends the link to the account's address.
func (a *Auth) resetNotice() notice.Kind {
	return notice.Kind{
		Name: resetKind, Email: true, On: resetKind,
		Tell: func(_ context.Context, _ db.DBTX, e events.Event) (*notice.Notice, error) {
			text := func(key string) string { v, _ := e.Detail[key].(string); return v }
			token := ""
			if raw := text("token_sealed"); raw != "" {
				sealed, err := base64.RawURLEncoding.DecodeString(raw)
				if err != nil {
					return nil, fmt.Errorf("password reset token: %w", err)
				}
				plain, err := a.d.Signer.Open(sealed)
				if err != nil {
					return nil, fmt.Errorf("password reset token: %w", err)
				}
				token = string(plain)
			} else if legacy := text("token"); legacy != "" {
				token = legacy
			}
			if token == "" {
				return nil, nil
			}
			return &notice.Notice{
				Addresses: []string{text("address")}, Locale: text("locale"), Link: "/reset-password#" + token,
				Params: map[string]string{"username": text("username")},
			}, nil
		},
		Texts: map[string]notice.Text{
			"en": {Subject: "Set a new password", Body: "Someone asked to set a new password for {username}. Follow the link within half an hour to do so; if it was not you, ignore this email."},
			"zh": {Subject: "设置新密码", Body: "有人请求为 {username} 设置新密码。请在半小时内点击链接完成；如果不是你本人操作，请忽略这封邮件。"},
			"fr": {Subject: "Choisir un nouveau mot de passe", Body: "Quelqu'un a demandé un nouveau mot de passe pour {username}. Suivez le lien dans la demi-heure pour le choisir ; si ce n'était pas vous, ignorez cet e-mail."},
		},
	}
}

func (a *Auth) resetRoutes(r *api.API) {
	op := func(method, path, id string) api.Op { return api.Operation(method, path, id, "auth") }

	forgot := op(http.MethodPost, "/v1/auth/password/forgot", "forgot_password")
	forgot.Description = "Send the local accounts of a username or an email address a link to set a new password. It answers the same whether there is one."
	forgot.DefaultStatus = http.StatusAccepted
	api.Register(r, forgot, api.Public, func(ctx context.Context, req *api.Request, in *struct{ Body Forgotten }) (*struct{}, error) {
		return nil, a.forgot(ctx, req.Tx, in.Body)
	})

	reset := op(http.MethodPost, "/v1/auth/password/reset", "reset_password")
	reset.Description = "Set a new password with the link sent by email; every session of the account ends."
	reset.DefaultStatus = http.StatusNoContent
	api.Register(r, reset, api.Public, func(ctx context.Context, req *api.Request, in *struct{ Body PasswordReset }) (*struct{}, error) {
		return nil, a.reset(ctx, req.Tx, in.Body)
	})
}
