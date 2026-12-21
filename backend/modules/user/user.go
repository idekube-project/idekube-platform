// Package user owns accounts, the roles they hold, and how a request proves
// which account it acts for.
package user

import (
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/valkey-io/valkey-go"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Audience of access tokens.
const Access = "access"

const (
	Read      = "user:read"
	Write     = "user:write"
	RoleRead  = "role:read"
	RoleWrite = "role:write"
	// Act as another account, which those who hold it see as theirs.
	Impersonate = "user:impersonate"
	pattern     = `^[A-Za-z0-9][A-Za-z0-9._@-]{0,63}$`
	// Local accounts sign in with a password; others through their provider.
	Local = "local"
)

var usernameRE = regexp.MustCompile(pattern)

// Hook lets another module act on an account in the same transaction, e.g.
// give it a personal team when it is created.
type Hook func(ctx context.Context, tx *db.Tx, user store.User) error

type Users struct {
	d        *module.Deps
	cache    *authCache
	created  []Hook
	deleting []Hook
}

func New(d *module.Deps) *Users {
	u := &Users{d: d, cache: newAuthCache(authCacheTTL, authCacheMax)}
	if d != nil && d.Bus != nil {
		u.cache.subscribeBus(d.Bus)
	}
	return u
}

func (u *Users) notifyAuthz(tx *db.Tx, id uuid.UUID) {
	tx.OnCommit(func(ctx context.Context) {
		u.cache.invalidateUser(id)
		if u.d == nil || u.d.Bus == nil {
			return
		}
		if _, err := u.d.Bus.StreamAdd(ctx, authzStream, authzStreamMaxLen, map[string]string{"target": "user:" + id.String()}); err != nil {
			u.d.Bus.PublishAfter(AuthzTopic)(ctx)
			return
		}
		u.d.Bus.PublishAfter(authzUserTopic)(ctx)
	})
}

func (u *Users) notifyAuthzAll(tx *db.Tx) {
	tx.OnCommit(func(ctx context.Context) {
		u.cache.invalidateAll()
		if u.d != nil && u.d.Bus != nil {
			u.d.Bus.PublishAfter(AuthzTopic)(ctx)
		}
	})
}

// OnCreate runs hook whenever an account is created; at assembly only.
func (u *Users) OnCreate(hook Hook) { u.created = append(u.created, hook) }

// OnDelete runs hook when an account is scheduled for deletion; at assembly only.
func (u *Users) OnDelete(hook Hook) { u.deleting = append(u.deleting, hook) }

// Principal resolves what an account may do from the roles it holds.
func Principal(ctx context.Context, tx db.DBTX, u store.User) (*authz.Principal, error) {
	grants, err := store.New(tx).GrantsOf(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	held := make([]holding, len(grants))
	for i, g := range grants {
		held[i] = holding{&g.Name, &g.Builtin, g.Permissions}
	}
	return principal(u, held), nil
}

// holding is a role an account holds, as a query of it with its roles reads
// it: none when the account holds none.
type holding struct {
	role        *string
	builtin     *bool
	permissions []string
}

func principal(u store.User, grants []holding) *authz.Principal {
	return principalOf(u.ID, u.Username, grants)
}

func principalOf(id uuid.UUID, username string, grants []holding) *authz.Principal {
	roles := []string{}
	custom := map[string][]string{}
	for _, g := range grants {
		if g.role == nil {
			continue
		}
		roles = append(roles, *g.role)
		if !*g.builtin {
			custom[*g.role] = g.permissions
		}
	}
	return authz.NewPrincipal(id, username, roles, custom)
}

const (
	apiTokenUsedKey        = "api_token_used"
	apiTokenUsedTTL        = 24 * time.Hour
	apiTokenFlushBatch     = 500
	apiTokenFlushMaxRounds = 1000
)

// Deletes the token-usage entries that still hold what was read, so that newer
// usage recorded meanwhile survives.
var forgetTokenUsed = valkey.NewLuaScript(`
for i = 1, #ARGV, 2 do
  if redis.call('HGET', KEYS[1], ARGV[i]) == ARGV[i + 1] then
    redis.call('HDEL', KEYS[1], ARGV[i])
  end
end
return 0`)

func (u *Users) touchAPIToken(ctx context.Context, q db.DBTX, tokenID uuid.UUID, now time.Time) error {
	if u.d == nil || u.d.Bus == nil {
		return store.New(q).TouchAPIToken(ctx, tokenID)
	}
	client := u.d.Bus.Client
	key := u.d.Bus.Key(apiTokenUsedKey)
	ts := strconv.FormatInt(now.Unix(), 10)
	for _, r := range client.DoMulti(ctx,
		client.B().Hset().Key(key).FieldValue().FieldValue(tokenID.String(), ts).Build(),
		client.B().Expire().Key(key).Seconds(int64(apiTokenUsedTTL.Seconds())).Build(),
	) {
		if r.Error() != nil {
			return store.New(q).TouchAPIToken(ctx, tokenID)
		}
	}
	return nil
}

func (u *Users) bufferedTokenUsage(ctx context.Context, ids []uuid.UUID) map[uuid.UUID]time.Time {
	if len(ids) == 0 || u.d == nil || u.d.Bus == nil {
		return nil
	}
	fields := make([]string, len(ids))
	for i, id := range ids {
		fields[i] = id.String()
	}
	elems, err := u.d.Bus.Client.Do(ctx,
		u.d.Bus.Client.B().Hmget().Key(u.d.Bus.Key(apiTokenUsedKey)).Field(fields...).Build(),
	).ToArray()
	if err != nil {
		return nil
	}
	out := make(map[uuid.UUID]time.Time, len(ids))
	for i, elem := range elems {
		if i >= len(ids) {
			break
		}
		raw, err := elem.ToString()
		if err != nil || raw == "" {
			continue
		}
		if seconds, err := strconv.ParseInt(raw, 10, 64); err == nil {
			out[ids[i]] = time.Unix(seconds, 0).UTC()
		}
	}
	return out
}

// FlushTokenUsage writes buffered API token last-used timestamps to PostgreSQL in bounded chunks.
func (u *Users) FlushTokenUsage(ctx context.Context, job *jobs.Job) error {
	if u.d == nil || u.d.Bus == nil {
		job.Result = map[string]int{"flushed": 0}
		return nil
	}
	client := u.d.Bus.Client
	key := u.d.Bus.Key(apiTokenUsedKey)
	var cursor uint64
	total := 0
	for range apiTokenFlushMaxRounds {
		entry, err := client.Do(ctx, client.B().Hscan().Key(key).Cursor(cursor).Count(apiTokenFlushBatch).Build()).AsScanEntry()
		if err != nil {
			return err
		}
		if len(entry.Elements) >= 2 {
			ids := make([]uuid.UUID, 0, len(entry.Elements)/2)
			usedAt := make([]time.Time, 0, len(entry.Elements)/2)
			for i := 0; i+1 < len(entry.Elements); i += 2 {
				id, err := uuid.Parse(entry.Elements[i])
				if err != nil {
					continue
				}
				seconds, err := strconv.ParseInt(entry.Elements[i+1], 10, 64)
				if err != nil {
					continue
				}
				ids = append(ids, id)
				usedAt = append(usedAt, time.Unix(seconds, 0).UTC())
			}
			if len(ids) > 0 {
				if err := store.New(u.d.Pool).TouchAPITokens(ctx, store.TouchAPITokensParams{
					Ids:    ids,
					UsedAt: usedAt,
				}); err != nil {
					return err
				}
				total += len(ids)
			}
			for i := 0; i < len(entry.Elements); i += 2 * apiTokenFlushBatch {
				end := min(i+2*apiTokenFlushBatch, len(entry.Elements))
				if end-i < 2 {
					break
				}
				if err := forgetTokenUsed.Exec(ctx, client, []string{key}, entry.Elements[i:end]).Error(); err != nil {
					return err
				}
			}
		}
		cursor = entry.Cursor
		if cursor == 0 {
			break
		}
	}
	job.Result = map[string]int{"flushed": total}
	return nil
}

// IsDelegatedTokenCached reports from the in-memory token cache (zero DB/Valkey
// I/O) whether bearer token belongs to an active delegated service token.
func (u *Users) IsDelegatedTokenCached(token string) bool {
	if !strings.HasPrefix(token, TokenPrefix) || u.cache == nil {
		return false
	}
	var digest [32]byte
	copy(digest[:], security.Digest(token))
	return u.cache.isDelegatedCached(digest)
}

// Authenticate resolves an access token, or an API token, to an active
// account. Mutating, personal and fresh requests bypass the in-memory cache and
// validate live status, credentials_version, session liveness, and impersonator
// state directly against q; read-only GET/HEAD may use the short principal
// cache while still verifying Valkey session liveness and credentials version.
func (u *Users) Authenticate(ctx context.Context, q db.DBTX, token string) (*authz.Principal, error) {
	invalid := apierr.Unauthorized("invalid_token", "invalid or expired token")
	fresh := api.FreshAuth(ctx)
	if strings.HasPrefix(token, TokenPrefix) {
		var digest [32]byte
		copy(digest[:], security.Digest(token))
		var (
			entry cachedToken
			err   error
		)
		if fresh {
			entry, err = loadTokenLive(ctx, q, digest)
		} else {
			entry, err = u.cache.loadToken(ctx, q, digest)
		}
		if err != nil {
			return nil, err
		}
		now := u.cache.now().UTC()
		if u.cache.claimTokenTouch(digest, entry.tokenID, entry.usedAt, now) {
			if err := u.touchAPIToken(ctx, q, entry.tokenID, now); err != nil {
				u.cache.releaseTokenTouch(entry.tokenID, now)
				return nil, err
			}
		}
		return entry.principal, nil
	}
	claims, err := u.d.Signer.DecodeClaims(Access, token)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(claims.Subject)
	if err != nil || claims.Session == "" {
		return nil, invalid
	}
	var (
		p       *authz.Principal
		version int64
	)
	if fresh {
		p, version, err = PrincipalWithVersion(ctx, q, id)
	} else {
		p, version, err = u.cache.loadUserVersionAtLeast(ctx, q, id, claims.CredentialsVersion)
	}
	if err != nil {
		return nil, err
	}
	var sessions *Sessions
	if u.d != nil && u.d.Bus != nil {
		sessions = u.Sessions()
	}
	if sessions != nil {
		active, err := sessions.Verify(ctx, id, claims.Session, version, claims.CredentialsVersion, claims.Actor == nil)
		if err != nil {
			return nil, err
		}
		if !active {
			return nil, invalid
		}
	} else if claims.CredentialsVersion != nil && *claims.CredentialsVersion != version {
		return nil, invalid
	}
	p.Session = claims.Session
	p.CredentialsVersion = version
	if act := claims.Actor; act != nil {
		imp, err := verifyImpersonator(ctx, q, u.cache, sessions, act, p, fresh)
		if err != nil {
			return nil, err
		}
		p.Impersonator = imp
	}
	return p, nil
}

// VerifyImpersonator checks that an impersonator is still active, within Until,
// bound to a live parent session at their current credentials_version, and
// still holds user:impersonate plus every permission of target.
func VerifyImpersonator(ctx context.Context, q db.DBTX, cache *PrincipalCache, sessions *Sessions, by *security.Actor, target *authz.Principal, fresh bool) (*authz.Impersonator, error) {
	var c *authCache
	if cache != nil {
		c = cache.cache
	}
	return verifyImpersonator(ctx, q, c, sessions, by, target, fresh)
}

func verifyImpersonator(ctx context.Context, q db.DBTX, cache *authCache, sessions *Sessions, by *security.Actor, target *authz.Principal, fresh bool) (*authz.Impersonator, error) {
	if by == nil {
		return nil, nil
	}
	invalid := apierr.Unauthorized("invalid_token", "invalid or expired token")
	until := time.Unix(by.Until, 0)
	if !until.After(time.Now()) {
		return nil, invalid
	}
	impID, err := uuid.Parse(by.Subject)
	if err != nil || target == nil || impID == target.ID {
		return nil, invalid
	}
	if by.CredentialsVersion == nil || by.Session == "" {
		return nil, invalid
	}
	var (
		imp        *authz.Principal
		impVersion int64
	)
	if fresh || cache == nil {
		imp, impVersion, err = PrincipalWithVersion(ctx, q, impID)
	} else {
		imp, impVersion, err = cache.loadUserVersionAtLeast(ctx, q, impID, by.CredentialsVersion)
	}
	if err != nil {
		if _, denied := errors.AsType[*apierr.Error](err); denied {
			return nil, invalid
		}
		return nil, err
	}
	if impVersion != *by.CredentialsVersion {
		return nil, invalid
	}
	if sessions != nil {
		active, err := sessions.Verify(ctx, impID, by.Session, impVersion, by.CredentialsVersion, false)
		if err != nil {
			return nil, err
		}
		if !active {
			return nil, invalid
		}
	}
	if !imp.Can(Impersonate) || !imp.Covers(target.Permissions()) {
		return nil, invalid
	}
	ver := *by.CredentialsVersion
	return &authz.Impersonator{
		ID:                 impID,
		Username:           by.Username,
		Until:              until,
		Session:            by.Session,
		CredentialsVersion: &ver,
	}, nil
}

// PrincipalOf is who an active account is, with what it may do.
func PrincipalOf(ctx context.Context, q db.DBTX, id uuid.UUID) (*authz.Principal, error) {
	p, _, err := PrincipalWithVersion(ctx, q, id)
	return p, err
}

// PrincipalWithVersion returns an active account's principal alongside its
// current credentials_version.
func PrincipalWithVersion(ctx context.Context, q db.DBTX, id uuid.UUID) (*authz.Principal, int64, error) {
	rows, err := store.New(q).Bearer(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	if len(rows) == 0 || rows[0].Status != "active" {
		return nil, 0, apierr.Unauthorized("account_inactive", "account is not active")
	}
	grants := make([]holding, len(rows))
	for i, row := range rows {
		grants[i] = holding{row.Role, row.Builtin, row.Permissions}
	}
	return principalOf(rows[0].ID, rows[0].Username, grants), rows[0].CredentialsVersion, nil
}

// ScopeToToken rechecks a workspace credential's parent token on the primary.
func ScopeToToken(ctx context.Context, q db.DBTX, p *authz.Principal, id uuid.UUID) (*authz.Principal, error) {
	token, err := store.New(q).LiveAPIToken(ctx, store.LiveAPITokenParams{ID: id, UserID: p.ID})
	if err != nil {
		return nil, err
	}
	return p.WithToken(token.Prefix, token.Scopes), nil
}

// Sessions are the sign-in sessions of every account.
func (u *Users) Sessions() *Sessions {
	return NewSessions(u.d.Bus, u.d.Signer)
}

// Get returns a user that is not under deletion, locking its row on request.
func Get(ctx context.Context, tx *db.Tx, id uuid.UUID, lock bool) (store.User, error) {
	q := store.New(tx)
	fetch := q.GetUser
	if lock {
		fetch = q.LockUser
	}
	user, err := fetch(ctx, id)
	if db.IsNotFound(err) || err == nil && user.Status == "deleting" {
		return store.User{}, apierr.NotFound("not_found", "user not found")
	}
	return user, err
}

// ByUsername finds a user regardless of case; nil when there is none.
func ByUsername(ctx context.Context, tx db.DBTX, username string) (*store.User, error) {
	user, err := store.New(tx).GetUserByUsername(ctx, username)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// roles loads named roles and checks that the actor may hand every one of
// them out. A nil actor is the platform itself.
func roles(ctx context.Context, tx *db.Tx, actor *authz.Principal, names []string) error {
	rows, err := store.New(tx).GetRoles(ctx, names)
	if err != nil {
		return err
	}
	found := map[string]store.Role{}
	for _, row := range rows {
		found[row.Name] = row
	}
	for _, name := range names {
		role, ok := found[name]
		if !ok {
			return apierr.NotFound("not_found", "unknown role '%s'", name)
		}
		granted := role.Permissions
		if role.Builtin {
			granted = authz.PermissionsOf(name)
		}
		if actor != nil && !actor.Covers(granted) {
			return apierr.Forbidden("forbidden", "role '%s' is beyond your own permissions", name)
		}
	}
	return nil
}

// MustManage lets an actor manage only accounts whose roles it covers itself.
func MustManage(ctx context.Context, tx *db.Tx, actor *authz.Principal, user store.User) error {
	target, err := Principal(ctx, tx, user)
	if err != nil {
		return err
	}
	if !actor.Covers(target.Permissions()) {
		return apierr.Forbidden("forbidden", "the account holds permissions beyond your own")
	}
	return nil
}

func setRoles(ctx context.Context, tx *db.Tx, id uuid.UUID, names []string) error {
	q := store.New(tx)
	if err := q.ClearRoles(ctx, id); err != nil {
		return err
	}
	return q.AddRoles(ctx, store.AddRolesParams{UserID: id, Roles: names})
}

func distinct(names []string) []string {
	out := slices.Clone(names)
	slices.Sort(out)
	return slices.Compact(out)
}

// Create adds an account. A nil actor is the platform itself, e.g. the
// bootstrap administrator or a first single sign-on.
func (u *Users) Create(ctx context.Context, tx *db.Tx, actor *authz.Principal, in UserCreate) (store.User, error) {
	if in.Roles == nil {
		in.Roles = []string{authz.Default}
	}
	in.Roles = distinct(in.Roles)
	if err := roles(ctx, tx, actor, in.Roles); err != nil {
		return store.User{}, err
	}
	row := store.CreateUserParams{
		Username: in.Username, Email: in.Email.Ptr(), DisplayName: in.DisplayName, Source: cmp.Or(in.Source, Local),
	}
	if in.Password.Valid {
		hash, err := u.d.Passwords.Hash(ctx, in.Password.Value)
		if err != nil {
			return store.User{}, err
		}
		row.PasswordHash = &hash
	}
	var user store.User
	err := tx.Nested(ctx, func(tx *db.Tx) (err error) {
		user, err = store.New(tx).CreateUser(ctx, row)
		return err
	})
	if db.IsUniqueViolation(err) {
		return store.User{}, apierr.Conflict("username_taken", "username '%s' is taken", in.Username)
	}
	if err != nil {
		return store.User{}, err
	}
	if err := setRoles(ctx, tx, user.ID, in.Roles); err != nil {
		return store.User{}, err
	}
	for _, hook := range u.created {
		if err := hook(ctx, tx, user); err != nil {
			return store.User{}, err
		}
	}
	return user, u.d.Audit.Record(ctx, tx, actor, "user.create", user.ID.String(),
		audit.Detail{"username": user.Username, "roles": in.Roles})
}

// Reset sets the password of a local account that proved it reads its
// email, if nothing changed its credentials since the link was sent, and
// signs it out everywhere.
func (u *Users) Reset(ctx context.Context, tx *db.Tx, id uuid.UUID, version int64, password string) (store.User, error) {
	user, err := Get(ctx, tx, id, true)
	if err == nil && (user.Source != Local || user.Status != "active" || user.CredentialsVersion != version) {
		err = apierr.BadRequest("reset_link_invalid", "the link is no longer valid: ask for another")
	}
	if apierr.IsNotFound(err) {
		err = apierr.BadRequest("reset_link_invalid", "the link is no longer valid: ask for another")
	}
	if err != nil {
		return user, err
	}
	hash, err := u.d.Passwords.Hash(ctx, password)
	if err != nil {
		return user, err
	}
	user.PasswordHash = &hash
	if user.CredentialsVersion, err = store.New(tx).SignOut(ctx, user.ID); err != nil {
		return user, err
	}
	u.notifyAuthz(tx, user.ID)
	tx.OnCommit(func(ctx context.Context) {
		if err := u.Sessions().RevokeAll(ctx, user.ID, ""); err != nil {
			slog.ErrorContext(ctx, "signing an account out failed", "logger", "user", "error", err)
		}
	})
	return save(ctx, tx, user)
}

// LocalByEmail lists the local accounts that use an address.
func LocalByEmail(ctx context.Context, q db.DBTX, email string) ([]store.User, error) {
	return store.New(q).LocalByEmail(ctx, email)
}

// external refuses a password to an account that signs in through its
// identity provider: its provider alone says who signs in to it.
func external() error {
	return apierr.Forbidden("external_account", "this account signs in through its identity provider and has no password")
}

func save(ctx context.Context, tx *db.Tx, user store.User) (store.User, error) {
	return store.New(tx).UpdateUser(ctx, store.UpdateUserParams{
		ID: user.ID, Email: user.Email, DisplayName: user.DisplayName, PasswordHash: user.PasswordHash,
		Status: user.Status, Locale: user.Locale, Tags: user.Tags, Note: user.Note,
	})
}

// UserStatus is the explicit lifecycle state of a user row.
type UserStatus string

const (
	StatusActive   UserStatus = "active"
	StatusDisabled UserStatus = "disabled"
	StatusDeleting UserStatus = "deleting"
)

func (from UserStatus) CanTransition(to UserStatus) error {
	if from == StatusDeleting {
		return apierr.NotFound("not_found", "user not found")
	}
	if to != StatusActive && to != StatusDisabled {
		return apierr.Invalid("status: must be active or disabled")
	}
	return nil
}

func (u *Users) Update(ctx context.Context, tx *db.Tx, actor *authz.Principal, user store.User, in UserUpdate) (store.User, error) {
	if err := MustManage(ctx, tx, actor, user); err != nil {
		return user, err
	}
	if actor.ID == user.ID && (in.Roles != nil || in.Status != nil) {
		return user, apierr.Forbidden("forbidden", "you cannot change your own roles or status")
	}
	if in.Roles != nil {
		names := distinct(in.Roles)
		if err := roles(ctx, tx, actor, names); err != nil {
			return user, err
		}
		if err := setRoles(ctx, tx, user.ID, names); err != nil {
			return user, err
		}
	}
	if in.Status != nil {
		if err := UserStatus(user.Status).CanTransition(UserStatus(*in.Status)); err != nil {
			return user, err
		}
		user.Status = *in.Status
	}
	if in.DisplayName != nil {
		user.DisplayName = *in.DisplayName
	}
	if in.Password != nil && user.Source != Local {
		return user, external()
	}
	if in.Password != nil {
		hash, err := u.d.Passwords.Hash(ctx, *in.Password)
		if err != nil {
			return store.User{}, err
		}
		user.PasswordHash = &hash
	}
	// A password set for someone, or an account stopped, signs it out:
	// whoever had it before keeps no session, nor gets one back with it.
	if in.Password != nil || user.Status != "active" {
		version, err := store.New(tx).SignOut(ctx, user.ID)
		if err != nil {
			return user, err
		}
		user.CredentialsVersion = version
		tx.OnCommit(func(ctx context.Context) {
			if err := u.Sessions().RevokeAll(ctx, user.ID, ""); err != nil {
				slog.ErrorContext(ctx, "signing an account out failed", "logger", "user", "error", err)
			}
		})
	}
	if in.Email.Set {
		user.Email = in.Email.Ptr()
	}
	if in.Tags != nil {
		tags := distinct(*in.Tags)
		for _, tag := range tags {
			if tag == "" || strings.TrimSpace(tag) != tag || utf8.RuneCountInString(tag) > 32 || strings.Contains(tag, ",") {
				return user, apierr.Invalid("a tag is 1 to 32 characters, without a comma or spaces at its ends: %q", tag)
			}
		}
		user.Tags = tags
	}
	if in.Note != nil {
		user.Note = *in.Note
	}
	updated, err := save(ctx, tx, user)
	if err != nil {
		return user, err
	}
	if in.Roles != nil || in.Status != nil || in.Password != nil || user.Status != "active" {
		u.notifyAuthz(tx, user.ID)
	}
	return updated, u.d.Audit.Record(ctx, tx, actor, "user.update", user.ID.String(),
		audit.Detail{"username": updated.Username, "fields": in.fields()})
}

func (u *Users) Delete(ctx context.Context, tx *db.Tx, actor *authz.Principal, user store.User) error {
	if err := MustManage(ctx, tx, actor, user); err != nil {
		return err
	}
	if actor.ID == user.ID {
		return apierr.Forbidden("forbidden", "you cannot delete yourself")
	}
	// The row stays until everything it owns is torn down; see CollectDeleted.
	if version, err := store.New(tx).SignOut(ctx, user.ID); err != nil {
		return err
	} else {
		user.CredentialsVersion = version
	}
	updated, err := store.New(tx).MarkUserDeleting(ctx, user.ID)
	if db.IsNotFound(err) {
		return apierr.NotFound("not_found", "user not found")
	}
	if err != nil {
		return err
	}
	user = updated
	u.notifyAuthz(tx, user.ID)
	tx.OnCommit(func(ctx context.Context) {
		if err := u.Sessions().RevokeAll(ctx, user.ID, ""); err != nil {
			slog.ErrorContext(ctx, "signing an account out failed", "logger", "user", "error", err)
		}
	})
	for _, hook := range u.deleting {
		if err := hook(ctx, tx, user); err != nil {
			return err
		}
	}
	return u.d.Audit.Record(ctx, tx, actor, "user.delete", user.ID.String(), audit.Detail{"username": user.Username})
}

// Holders lists the active accounts that hold a permission, e.g. to tell
// those who look after what it is about.
func Holders(ctx context.Context, q db.DBTX, permission string) ([]uuid.UUID, error) {
	return store.New(q).Holders(ctx, store.HoldersParams{Permission: permission, Builtin: authz.Granting(permission)})
}

// CollectDeleted removes users under deletion once nothing references them any more.
func (u *Users) CollectDeleted(ctx context.Context, job *jobs.Job) error {
	collected := 0
	err := db.In(ctx, u.d.Pool, func(tx *db.Tx) error {
		ids, err := store.New(tx).ListDeletingUsers(ctx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			err := tx.Nested(ctx, func(tx *db.Tx) error { return store.New(tx).DeleteUser(ctx, id) })
			if db.IsForeignKeyViolation(err) {
				continue
			}
			if err != nil {
				return err
			}
			collected++
		}
		return nil
	})
	job.Result = map[string]int{"collected": collected}
	return err
}

// Arbitrary constant: serializes concurrent `idekube migrate` runs.
const bootstrapLock = 0x1DE0001

// Bootstrap creates the first administrator unless an account of that name
// exists. It returns the password it generated when none was given.
func (u *Users) Bootstrap(ctx context.Context, pool *pgxpool.Pool, username, password string) (string, error) {
	if !usernameRE.MatchString(username) {
		return "", errors.New("the bootstrap administrator's username is not valid")
	}
	if password != "" && (len(password) < 8 || len(password) > 256) {
		return "", errors.New("the bootstrap administrator's password must have 8 to 256 characters")
	}
	generated := ""
	err := db.In(ctx, pool, func(tx *db.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", bootstrapLock); err != nil {
			return err
		}
		existing, err := ByUsername(ctx, tx, username)
		if err != nil || existing != nil {
			return err
		}
		if password == "" {
			generated = security.Token(12)
			password = generated
		}
		_, err = u.Create(ctx, tx, nil, UserCreate{
			Username: username, Password: api.Some(password), Roles: []string{authz.SuperAdmin, authz.Default},
		})
		return err
	})
	return generated, err
}

func (u *Users) setup(ctx context.Context) error {
	cfg := u.d.Config
	generated, err := u.Bootstrap(ctx, u.d.Pool, cfg.BootstrapAdminUsername, cfg.BootstrapAdminPassword)
	if generated != "" {
		slog.Warn("created the first administrator", "username", cfg.BootstrapAdminUsername)
		// Written directly to stderr rather than structured logs so log
		// aggregators do not archive the bootstrap credential.
		_, _ = fmt.Fprintf(os.Stderr, "idekube: bootstrap administrator %q password: %s\n", cfg.BootstrapAdminUsername, generated)
	}
	return err
}

var permissions = []authz.Permission{
	{Name: Read, Description: "See every account."},
	{Name: Write, Description: "Create, change, disable and delete accounts whose roles you hold."},
	{Name: RoleRead, Description: "See the roles and what they grant."},
	{Name: RoleWrite, Description: "Create, change and delete custom roles within your own permissions."},
	{Name: Impersonate, Description: "Act as an account that holds no permission you do not, for an hour, recorded as you."},
}

func (u *Users) Module() *module.Module {
	return &module.Module{
		Name:        "user",
		Migrations:  module.Migrations(migrations),
		Actions:     []string{"user.create", "user.update", "user.delete", "user.unblock", "user.password_change", "user.sessions_revoke", "user.token_create", "user.token_delete", "user.ssh_key_add", "user.ssh_key_delete", "role.create", "role.update", "role.delete"},
		Routes:      u.routes,
		Permissions: permissions,
		Grants: map[string][]string{
			"admin":   {Read, Write, RoleRead, RoleWrite},
			"hr":      {Read, Write, RoleRead},
			"monitor": {Read},
			"auditor": {Read, RoleRead},
		},
		Jobs: []jobs.Kind{
			{Name: "user.collect_deleted", Every: 30 * time.Second, Run: u.CollectDeleted},
			{Name: "user.flush_token_usage", Every: time.Minute, Run: u.FlushTokenUsage},
			{Name: "user.prune_tokens", Every: 24 * time.Hour, Priority: jobs.PriorityLow, Run: func(ctx context.Context, job *jobs.Job) error {
				pruned, err := store.New(u.d.Pool).PruneTokens(ctx)
				job.Result = map[string]int64{"pruned": pruned}
				return err
			}},
		},
		Setup: u.setup,
	}
}

// Validate checks an account that does not come through the API, whose input
// the API would have validated, e.g. one created on a first single sign-on.
func Validate(in UserCreate) error {
	if !usernameRE.MatchString(in.Username) {
		return fmt.Errorf("username %q is not valid", in.Username)
	}
	if in.Email.Valid {
		if _, err := mail.ParseAddress(in.Email.Value); err != nil {
			return fmt.Errorf("email %q is not valid", in.Email.Value)
		}
	}
	return nil
}

// Identified is the account an identity of an outside provider stands for,
// e.g. an LMS's user; false when none is linked to it.
func Identified(ctx context.Context, tx *db.Tx, provider, subject string) (store.User, bool, error) {
	id, err := store.New(tx).GetIdentity(ctx, store.GetIdentityParams{Provider: provider, Subject: subject})
	if db.IsNotFound(err) {
		return store.User{}, false, nil
	}
	if err != nil {
		return store.User{}, false, err
	}
	u, err := Get(ctx, tx, id, false)
	return u, err == nil, err
}

// Identify links an identity of an outside provider to an account.
func Identify(ctx context.Context, tx *db.Tx, provider, subject string, account uuid.UUID) error {
	return store.New(tx).CreateIdentity(ctx, store.CreateIdentityParams{Provider: provider, Subject: subject, UserID: account})
}
