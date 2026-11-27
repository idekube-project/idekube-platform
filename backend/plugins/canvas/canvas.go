// Package canvas is the plugin that connects the platform to Canvas, and to
// any LMS that speaks LTI 1.3: a teacher places an activity in a course,
// with the course files it starts from; a student who opens it lands in the
// platform and, signed in there and connected, works in a workspace that has
// those files.
//
// Teachers may bind a shared team of theirs to a course so its instructors
// administer it and learners who choose to join it share its quota; learners
// may also open activities in their own teams.
package canvas

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"embed"
	"encoding/base64"
	"math/big"
	"net/http"
	"sync"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/sync/singleflight"

	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules"
	"github.com/idekube-project/idekube-platform/backend/plugins/canvas/store"
)

const (
	Name           = "canvas"
	Manage         = "canvas:manage"
	platformsTopic = "canvas.platforms"
)

type Settings struct {
	MaxFilesMB int `json:"max_files_mb" unit:"mebibytes" minimum:"1" maximum:"10240" doc:"The course files of an activity may add up to this much."`
}

var Section = settings.New("canvas", "Canvas", func() Settings { return Settings{MaxFilesMB: 200} })

//go:embed migrations/*.sql
var migrations embed.FS

type jwksVerifier struct {
	kf     keyfunc.Keyfunc
	cancel context.CancelFunc
}

type Canvas struct {
	d *module.Deps
	p *modules.Platform
	// The keys of each platform, fetched from its JWKS and kept fresh.
	mu         sync.Mutex
	verifier   map[string]jwksVerifier
	refreshing singleflight.Group
	ctx        context.Context
	stop       context.CancelFunc
}

func New(d *module.Deps, p *modules.Platform) *module.Module {
	ctx, stop := context.WithCancel(context.Background())
	c := &Canvas{d: d, p: p, verifier: map[string]jwksVerifier{}, ctx: ctx, stop: stop}
	if d.Bus != nil {
		d.Bus.Subscribe(platformsTopic, c.pruneVerifiers)
	}
	p.Workspaces.Contribute(c.contribution())
	return &module.Module{
		Name:    Name,
		Actions: []string{"canvas.register", "canvas.update", "canvas.unregister", "canvas.course", "canvas.place", "canvas.connect", "canvas.disconnect"},
		Plugin: &plugin.Info{
			Title:       "Canvas",
			Description: "Lets teachers place activities with their course files in Canvas, and any LMS that speaks LTI 1.3, from which students land in a workspace.",
		},
		Migrations:  module.Migrations(migrations),
		Routes:      c.routes,
		Settings:    []settings.Entry{Section},
		Permissions: []authz.Permission{{Name: Manage, Description: "Register the platform with LMS installations and configure them."}},
		DomainScopes: []authz.DomainScope{
			{Name: "canvas:read", Description: "Read your LMS launches, connections, and course activities."},
			{Name: "canvas:write", Description: "Manage your LMS connections, course teams, and activity workspaces."},
		},
		Grants: map[string][]string{"admin": {Manage}},
		Setup:  c.setup,
		Stop:   func(context.Context) { stop() },
		Jobs: []jobs.Kind{
			{Name: "canvas.snapshot", Run: c.snapshot, Timeout: 30 * time.Minute},
			{Name: "canvas.cleanup_platform", Priority: jobs.PriorityLow, Run: c.cleanupPlatform},
			{Name: "canvas.gc", Every: 6 * time.Hour, Priority: jobs.PriorityLow, Run: c.gcBundles},
		},
		Reseal: c.reseal,
	}
}

func (c *Canvas) reseal(ctx context.Context, tx *db.Tx) (int, error) {
	q := store.New(tx)
	count := 0
	keys, err := q.ListKeys(ctx)
	if err != nil {
		return 0, err
	}
	for _, k := range keys {
		sealed, changed, err := c.d.Signer.Reseal(k.PrivateKey)
		if err != nil {
			return count, err
		}
		if !changed {
			continue
		}
		if err := q.UpdateKeyPrivateKey(ctx, store.UpdateKeyPrivateKeyParams{Kid: k.Kid, PrivateKey: sealed}); err != nil {
			return count, err
		}
		count++
	}
	platforms, err := q.ListPlatformsForReseal(ctx)
	if err != nil {
		return count, err
	}
	for _, p := range platforms {
		sealed, changed, err := c.d.Signer.Reseal(p.APIClientSecret)
		if err != nil {
			return count, err
		}
		if !changed {
			continue
		}
		if err := q.UpdatePlatformSecret(ctx, store.UpdatePlatformSecretParams{ID: p.ID, APIClientSecret: sealed}); err != nil {
			return count, err
		}
		count++
	}
	tokens, err := q.ListTokensForReseal(ctx)
	if err != nil {
		return count, err
	}
	for _, tok := range tokens {
		access, changedA, err := c.d.Signer.Reseal(tok.AccessToken)
		if err != nil {
			return count, err
		}
		refresh := tok.RefreshToken
		changedR := false
		if len(tok.RefreshToken) > 0 {
			if refresh, changedR, err = c.d.Signer.Reseal(tok.RefreshToken); err != nil {
				return count, err
			}
		}
		if !changedA && !changedR {
			continue
		}
		if err := q.UpdateTokenSealed(ctx, store.UpdateTokenSealedParams{
			UserID: tok.UserID, PlatformID: tok.PlatformID, AccessToken: access, RefreshToken: refresh,
		}); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// setup makes the key the platform signs with, the first time.
func (c *Canvas) setup(ctx context.Context) error {
	return db.In(ctx, c.d.Pool, func(tx *db.Tx) error {
		if _, err := tx.Exec(ctx, "LOCK TABLE canvas_keys IN EXCLUSIVE MODE"); err != nil {
			return err
		}
		_, err := store.New(tx).SigningKey(ctx)
		if !db.IsNotFound(err) {
			return err
		}
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return err
		}
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return err
		}
		return store.New(tx).AddKey(ctx, store.AddKeyParams{
			Kid: time.Now().UTC().Format("20060102T150405Z"), PrivateKey: c.d.Signer.Seal(der),
		})
	})
}

// sign signs claims with the newest key.
func (c *Canvas) sign(ctx context.Context, claims jwt.MapClaims) (string, error) {
	row, err := store.New(c.d.Pool).SigningKey(ctx)
	if err != nil {
		return "", err
	}
	der, err := c.d.Signer.Open(row.PrivateKey)
	if err != nil {
		return "", err
	}
	key, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return "", err
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = row.Kid
	return token.SignedString(key)
}

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// jwks are the public keys platforms check what it signs against.
func (c *Canvas) jwks(ctx context.Context) ([]jwk, error) {
	rows, err := store.New(c.d.Pool).ListKeys(ctx)
	if err != nil {
		return nil, err
	}
	keys := make([]jwk, 0, len(rows))
	for _, row := range rows {
		der, err := c.d.Signer.Open(row.PrivateKey)
		if err != nil {
			return nil, err
		}
		key, err := x509.ParsePKCS8PrivateKey(der)
		if err != nil {
			return nil, err
		}
		public := key.(*rsa.PrivateKey).PublicKey
		keys = append(keys, jwk{
			Kty: "RSA", Kid: row.Kid, Use: "sig", Alg: "RS256",
			N: base64.RawURLEncoding.EncodeToString(public.N.Bytes()),
			E: base64.RawURLEncoding.EncodeToString(big.NewInt(int64(public.E)).Bytes()),
		})
	}
	return keys, nil
}

// keys verifies what a platform signs, with its JWKS fetched once and again
// when it signs with a key not seen yet.
func (c *Canvas) keys(url string) (keyfunc.Keyfunc, error) {
	c.mu.Lock()
	if v, ok := c.verifier[url]; ok {
		c.mu.Unlock()
		return v.kf, nil
	}
	c.mu.Unlock()

	ctx, cancel := context.WithCancel(c.ctx)
	k, err := keyfunc.NewDefaultCtx(ctx, []string{url})
	if err != nil {
		cancel()
		return nil, err
	}
	c.mu.Lock()
	if c.ctx.Err() != nil {
		c.mu.Unlock()
		cancel()
		return nil, c.ctx.Err()
	}
	if existing, ok := c.verifier[url]; ok {
		c.mu.Unlock()
		cancel()
		return existing.kf, nil
	}
	c.verifier[url] = jwksVerifier{kf: k, cancel: cancel}
	c.mu.Unlock()
	return k, nil
}

// platformsChanged prunes unused JWKS refreshers on this replica once tx
// commits and nudges other replicas to do the same.
func (c *Canvas) platformsChanged(tx *db.Tx) {
	tx.OnCommit(func(ctx context.Context) {
		if err := c.pruneVerifiers(ctx); err != nil {
			logging.For("canvas").WarnContext(ctx, "pruning JWKS verifiers failed", "error", err)
		}
	})
	if c.d.Bus != nil {
		tx.OnCommit(c.d.Bus.PublishAfter(platformsTopic))
	}
}

// pruneVerifiers stops and removes cached JWKS refreshers for URLs no
// registered platform uses any longer.
func (c *Canvas) pruneVerifiers(ctx context.Context) error {
	c.mu.Lock()
	empty := len(c.verifier) == 0
	c.mu.Unlock()
	if empty {
		return nil
	}
	rows, err := store.New(c.d.Pool).ListPlatforms(ctx)
	if err != nil {
		return err
	}
	active := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		active[row.JWKSURL] = struct{}{}
	}
	c.retainVerifiers(active)
	return nil
}

// retainVerifiers cancels and removes any cached verifier whose URL is not in active.
func (c *Canvas) retainVerifiers(active map[string]struct{}) {
	var cancelled []context.CancelFunc
	c.mu.Lock()
	for u, v := range c.verifier {
		if _, ok := active[u]; !ok {
			delete(c.verifier, u)
			cancelled = append(cancelled, v.cancel)
		}
	}
	c.mu.Unlock()
	for _, cancel := range cancelled {
		cancel()
	}
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

var (
	// API and OAuth requests never follow redirects so bearer tokens cannot be
	// redirected to another host.
	client         = &http.Client{Timeout: 30 * time.Second, CheckRedirect: noRedirect}
	downloadClient = &http.Client{Timeout: 30 * time.Second}
)
