// Package user owns accounts, their roles and quotas, and how a request
// proves which account it acts for.
package user

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/core/tasks"
	"github.com/idekube-project/idekube-platform/backend/modules/audit"
	"github.com/idekube-project/idekube-platform/backend/modules/user/store"
)

// Audience of access tokens.
const Access = "access"

const usernamePattern = `^[A-Za-z0-9][A-Za-z0-9._@-]{0,63}$`

var usernameRE = regexp.MustCompile(usernamePattern)

type Quota struct {
	Workspaces int64 `json:"workspaces" required:"false" default:"10" minimum:"0"`
	CPUm       int64 `json:"cpu_m" required:"false" default:"8000" minimum:"0"`
	MemoryMB   int64 `json:"memory_mb" required:"false" default:"16384" minimum:"0"`
	StorageMB  int64 `json:"storage_mb" required:"false" default:"51200" minimum:"0"`
	GPU        int64 `json:"gpu" required:"false" default:"0" minimum:"0"`
}

func DefaultQuota() Quota {
	return Quota{Workspaces: 10, CPUm: 8000, MemoryMB: 16384, StorageMB: 51200}
}

func (q Quota) of(dimension string) int64 {
	return map[string]int64{
		"workspaces": q.Workspaces, "cpu_m": q.CPUm, "memory_mb": q.MemoryMB,
		"storage_mb": q.StorageMB, "gpu": q.GPU,
	}[dimension]
}

func quotaOf(used map[string]int64) Quota {
	return Quota{
		Workspaces: used["workspaces"], CPUm: used["cpu_m"], MemoryMB: used["memory_mb"],
		StorageMB: used["storage_mb"], GPU: used["gpu"],
	}
}

type Settings struct {
	DefaultQuota Quota `json:"default_quota"`
}

var Section = settings.New("users", "Users", func() Settings { return Settings{DefaultQuota: DefaultQuota()} })

type Users struct {
	d *module.Deps
}

func New(d *module.Deps) *Users {
	return &Users{d: d}
}

func PrincipalOf(u store.User) *authz.Principal {
	return &authz.Principal{ID: u.ID, Username: u.Username, Role: u.Role}
}

// Authenticate resolves an access token to an active account.
func (u *Users) Authenticate(ctx context.Context, tx *db.Tx, token string) (*authz.Principal, error) {
	subject, err := u.d.Signer.Decode(Access, token)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(subject)
	if err != nil {
		return nil, apierr.Unauthorized("invalid_token", "invalid or expired token")
	}
	user, err := store.New(tx).GetUser(ctx, id)
	if db.IsNotFound(err) || err == nil && user.Status != "active" {
		return nil, apierr.Unauthorized("account_inactive", "account is not active")
	}
	if err != nil {
		return nil, err
	}
	return PrincipalOf(user), nil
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

// LockOwner serializes changes to what one user owns. Every mutation of an
// owned resource starts here, and reads the resource again after it. Lock
// order is always owner, then workspace, then volume.
func LockOwner(ctx context.Context, tx *db.Tx, owner uuid.UUID) (store.User, error) {
	return Get(ctx, tx, owner, true)
}

func (u *Users) EffectiveQuota(user store.User) (Quota, error) {
	if len(user.Quota) == 0 || string(user.Quota) == "null" || string(user.Quota) == "{}" {
		return Section.Get().DefaultQuota, nil
	}
	quota := DefaultQuota()
	err := json.Unmarshal(user.Quota, &quota)
	return quota, err
}

// Delta is extra use of one quota dimension.
type Delta struct {
	Dimension string
	N         int64
}

// CheckQuota fails if adding delta would exceed the owner's quota, reporting
// the first dimension in the order given. Call it after LockOwner.
func (u *Users) CheckQuota(ctx context.Context, tx *db.Tx, owner uuid.UUID, delta ...Delta) error {
	user, err := Get(ctx, tx, owner, false)
	if err != nil {
		return err
	}
	quota, err := u.EffectiveQuota(user)
	if err != nil {
		return err
	}
	used, err := u.d.Ownership.Usage(ctx, tx, owner)
	if err != nil {
		return err
	}
	for _, extra := range delta {
		limit := quota.of(extra.Dimension)
		if extra.N > 0 && used[extra.Dimension]+extra.N > limit {
			return apierr.QuotaExceeded(extra.Dimension, "%s quota exceeded: %d used + %d requested > %d",
				extra.Dimension, used[extra.Dimension], extra.N, limit)
		}
	}
	return nil
}

func (u *Users) usage(ctx context.Context, tx *db.Tx, user store.User) (Usage, error) {
	quota, err := u.EffectiveQuota(user)
	if err != nil {
		return Usage{}, err
	}
	used, err := u.d.Ownership.Usage(ctx, tx, user.ID)
	return Usage{Quota: quota, Used: quotaOf(used)}, err
}

// mustCover lets an actor manage only roles that grant nothing beyond its own permissions.
func mustCover(actor *authz.Principal, role string) error {
	if !slices.Contains(authz.Roles(), role) {
		return apierr.NotFound("not_found", "unknown role '%s'", role)
	}
	for _, permission := range authz.PermissionsOf(role) {
		if !actor.Can(permission) {
			return apierr.Forbidden("forbidden", "role '%s' is beyond your own permissions", role)
		}
	}
	return nil
}

func isUniqueViolation(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pgErr.Code == "23505"
}

// Create adds an account. A nil actor is the platform itself, e.g. the
// bootstrap administrator or a first single sign-on.
func (u *Users) Create(ctx context.Context, tx *db.Tx, actor *authz.Principal, in UserCreate) (store.User, error) {
	if actor != nil {
		if err := mustCover(actor, in.Role); err != nil {
			return store.User{}, err
		}
	}
	row := store.CreateUserParams{
		Username: in.Username, Email: in.Email.Ptr(), DisplayName: in.DisplayName, Role: in.Role,
	}
	if in.Password.Valid {
		hash := security.HashPassword(in.Password.Value)
		row.PasswordHash = &hash
	}
	if in.Quota.Valid {
		row.Quota, _ = json.Marshal(in.Quota.Value)
	}
	var user store.User
	err := tx.Nested(ctx, func(tx *db.Tx) (err error) {
		user, err = store.New(tx).CreateUser(ctx, row)
		return err
	})
	if isUniqueViolation(err) {
		return store.User{}, apierr.Conflict("username_taken", "username '%s' is taken", in.Username)
	}
	if err != nil {
		return store.User{}, err
	}
	return user, audit.Record(ctx, tx, actor, "user.create", user.ID.String(),
		audit.Detail{"username": user.Username, "role": user.Role})
}

func (u *Users) Update(ctx context.Context, tx *db.Tx, actor *authz.Principal, user store.User, in UserUpdate) (store.User, error) {
	if err := mustCover(actor, user.Role); err != nil {
		return user, err
	}
	if actor.ID == user.ID && (in.Role != nil || in.Status != nil) {
		return user, apierr.Forbidden("forbidden", "you cannot change your own role or status")
	}
	row := store.UpdateUserParams{
		ID: user.ID, Email: user.Email, DisplayName: user.DisplayName, PasswordHash: user.PasswordHash,
		Role: user.Role, Status: user.Status, Quota: user.Quota,
	}
	if in.Role != nil {
		if err := mustCover(actor, *in.Role); err != nil {
			return user, err
		}
		row.Role = *in.Role
	}
	if in.Status != nil {
		row.Status = *in.Status
	}
	if in.DisplayName != nil {
		row.DisplayName = *in.DisplayName
	}
	if in.Password != nil {
		hash := security.HashPassword(*in.Password)
		row.PasswordHash = &hash
	}
	if in.Email.Set {
		row.Email = in.Email.Ptr()
	}
	if in.Quota.Set {
		row.Quota = nil
		if in.Quota.Valid {
			row.Quota, _ = json.Marshal(in.Quota.Value)
		}
	}
	updated, err := store.New(tx).UpdateUser(ctx, row)
	if err != nil {
		return user, err
	}
	return updated, audit.Record(ctx, tx, actor, "user.update", user.ID.String(),
		audit.Detail{"username": updated.Username, "fields": in.fields()})
}

func (u *Users) Delete(ctx context.Context, tx *db.Tx, actor *authz.Principal, user store.User) error {
	if err := mustCover(actor, user.Role); err != nil {
		return err
	}
	if actor.ID == user.ID {
		return apierr.Forbidden("forbidden", "you cannot delete yourself")
	}
	// The row stays until everything it owns is torn down; see collectDeleted.
	if _, err := store.New(tx).UpdateUser(ctx, store.UpdateUserParams{
		ID: user.ID, Email: user.Email, DisplayName: user.DisplayName, PasswordHash: user.PasswordHash,
		Role: user.Role, Status: "deleting", Quota: user.Quota,
	}); err != nil {
		return err
	}
	if err := u.d.Ownership.Release(ctx, tx, user.ID); err != nil {
		return err
	}
	return audit.Record(ctx, tx, actor, "user.delete", user.ID.String(), audit.Detail{"username": user.Username})
}

// CollectDeleted removes users under deletion once nothing references them any more.
func (u *Users) CollectDeleted(ctx context.Context) error {
	return db.In(ctx, u.d.Pool, func(tx *db.Tx) error {
		ids, err := store.New(tx).ListDeletingUsers(ctx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			err := tx.Nested(ctx, func(tx *db.Tx) error { return store.New(tx).DeleteUser(ctx, id) })
			if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23503" {
				continue
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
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
			Username: username, Password: api.Some(password), Role: authz.SuperAdmin,
		})
		return err
	})
	return generated, err
}

func (u *Users) Module() *module.Module {
	return &module.Module{
		Name:     "user",
		Routes:   u.routes,
		Settings: []settings.Entry{Section},
		Grants:   map[string][]string{"admin": {"user:read", "user:write"}},
		Tasks:    []tasks.Periodic{{Name: "user.collect_deleted", Interval: 30 * time.Second, Run: u.CollectDeleted}},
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
