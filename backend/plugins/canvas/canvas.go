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
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/outbound"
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
	MaxFilesMB           int  `json:"max_files_mb" unit:"mebibytes" minimum:"1" maximum:"10240" doc:"The course files of an activity may add up to this much."`
	AllowPrivateNetworks bool `json:"allow_private_networks" advanced:"true" doc:"Allow connecting to self-hosted LMS installations on private or loopback network addresses."`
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

var platformConstraints = map[string]*apierr.Error{
	"uq_canvas_platforms_issuer_client_id": apierr.Conflict("conflict", "this LMS issuer and client ID are already registered"),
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
		Constraints: platformConstraints,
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
			{Name: "canvas.cleanup_platform", Priority: jobs.PriorityLow, RunWhenInactive: true, Run: c.cleanupPlatform},
			{Name: "canvas.gc", Every: 6 * time.Hour, Priority: jobs.PriorityLow, RunWhenInactive: true, Run: c.gcBundles},
		},
		Reseal: c.reseal,
	}
}

const maxResealAttempts = 8

func (c *Canvas) reseal(ctx context.Context, tx *db.Tx) (int, error) {
	q := store.New(tx)
	count := 0
	keys, err := q.ListKeys(ctx)
	if err != nil {
		return 0, err
	}
	for _, k := range keys {
		updated, err := c.resealKey(ctx, q, k.Kid, k.PrivateKey)
		if err != nil {
			return count, err
		}
		if updated {
			count++
		}
	}
	platforms, err := q.ListPlatformsForReseal(ctx)
	if err != nil {
		return count, err
	}
	for _, p := range platforms {
		updated, err := c.resealPlatform(ctx, q, p.ID, p.APIClientSecret)
		if err != nil {
			return count, err
		}
		if updated {
			count++
		}
	}
	tokens, err := q.ListTokensForReseal(ctx)
	if err != nil {
		return count, err
	}
	for _, tok := range tokens {
		updated, err := c.resealToken(ctx, q, tok.UserID, tok.PlatformID, tok.AccessToken, tok.RefreshToken)
		if err != nil {
			return count, err
		}
		if updated {
			count++
		}
	}
	return count, nil
}

func (c *Canvas) resealKey(ctx context.Context, q *store.Queries, kid string, current []byte) (bool, error) {
	for range maxResealAttempts {
		sealed, changed, err := c.d.Signer.Reseal(current)
		if err != nil || !changed {
			return false, err
		}
		n, err := q.UpdateKeyPrivateKey(ctx, store.UpdateKeyPrivateKeyParams{
			Kid: kid, PrivateKey: sealed, OldPrivateKey: current,
		})
		if err != nil {
			return false, err
		}
		if n > 0 {
			return true, nil
		}
		fresh, err := q.GetKeyForReseal(ctx, kid)
		if db.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !c.d.Signer.Stale(fresh.PrivateKey) {
			return false, nil
		}
		current = fresh.PrivateKey
	}
	return false, fmt.Errorf("reseal contention on canvas key %s", kid)
}

func (c *Canvas) resealPlatform(ctx context.Context, q *store.Queries, platformID uuid.UUID, current []byte) (bool, error) {
	for range maxResealAttempts {
		sealed, changed, err := c.d.Signer.Reseal(current)
		if err != nil || !changed {
			return false, err
		}
		n, err := q.UpdatePlatformSecret(ctx, store.UpdatePlatformSecretParams{
			ID: platformID, APIClientSecret: sealed, OldApiClientSecret: current,
		})
		if err != nil {
			return false, err
		}
		if n > 0 {
			return true, nil
		}
		fresh, err := q.GetPlatformForReseal(ctx, platformID)
		if db.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !c.d.Signer.Stale(fresh.APIClientSecret) {
			return false, nil
		}
		current = fresh.APIClientSecret
	}
	return false, fmt.Errorf("reseal contention on canvas platform %s", platformID)
}

func (c *Canvas) resealToken(ctx context.Context, q *store.Queries, userID, platformID uuid.UUID, access, refresh []byte) (bool, error) {
	for range maxResealAttempts {
		newAccess, changedA, err := c.d.Signer.Reseal(access)
		if err != nil {
			return false, err
		}
		newRefresh := refresh
		changedR := false
		if len(refresh) > 0 {
			if newRefresh, changedR, err = c.d.Signer.Reseal(refresh); err != nil {
				return false, err
			}
		}
		if !changedA && !changedR {
			return false, nil
		}
		n, err := q.UpdateTokenSealed(ctx, store.UpdateTokenSealedParams{
			UserID: userID, PlatformID: platformID,
			AccessToken: newAccess, RefreshToken: newRefresh,
			OldAccessToken: access, OldRefreshToken: refresh,
		})
		if err != nil {
			return false, err
		}
		if n > 0 {
			return true, nil
		}
		fresh, err := q.GetTokenForReseal(ctx, store.GetTokenForResealParams{
			UserID: userID, PlatformID: platformID,
		})
		if db.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !c.d.Signer.Stale(fresh.AccessToken) && !c.d.Signer.Stale(fresh.RefreshToken) {
			return false, nil
		}
		access, refresh = fresh.AccessToken, fresh.RefreshToken
	}
	return false, fmt.Errorf("reseal contention on canvas token %s/%s", userID, platformID)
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
func (c *Canvas) sign(ctx context.Context, q db.DBTX, claims jwt.MapClaims) (string, error) {
	row, err := store.New(q).SigningKey(ctx)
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
func (c *Canvas) keys(jwksURL string) (keyfunc.Keyfunc, error) {
	if err := c.ctx.Err(); err != nil {
		return nil, err
	}
	allowPrivate := c.allowPrivate()
	parsed, err := url.Parse(strings.TrimSpace(jwksURL))
	if err != nil || parsed.Opaque != "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil {
		return nil, outbound.ErrInvalidScheme
	}
	if !allowPrivate {
		if ip, err := netip.ParseAddr(parsed.Hostname()); err == nil && !outbound.IsPublicAddr(ip) {
			return nil, errNotPublic
		}
	}

	c.mu.Lock()
	if v, ok := c.verifier[jwksURL]; ok {
		c.mu.Unlock()
		return v.kf, nil
	}
	c.mu.Unlock()

	if _, err := outbound.ValidateURL(c.ctx, jwksURL, allowPrivate); err != nil {
		if errors.Is(err, outbound.ErrNotPublic) {
			return nil, errNotPublic
		}
		return nil, err
	}
	ctx, cancel := context.WithCancel(c.ctx)
	k, err := keyfunc.NewDefaultOverrideCtx(ctx, []string{jwksURL}, keyfunc.Override{
		Client:      c.jwksHTTPClient(),
		HTTPTimeout: 15 * time.Second,
	})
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
	if existing, ok := c.verifier[jwksURL]; ok {
		c.mu.Unlock()
		cancel()
		return existing.kf, nil
	}
	c.verifier[jwksURL] = jwksVerifier{kf: k, cancel: cancel}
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

var (
	// API, OAuth, and dynamic registration requests never follow redirects so
	// bearer tokens cannot be redirected to another host.
	publicAPITransport  = outbound.NewTransport(outbound.Options{})
	privateAPITransport = outbound.NewTransport(outbound.Options{AllowPrivate: true})
	publicAPIClient     = &http.Client{
		Timeout:       30 * time.Second,
		Transport:     publicAPITransport,
		CheckRedirect: outbound.NoRedirect,
	}
	privateAPIClient = &http.Client{
		Timeout:       30 * time.Second,
		Transport:     privateAPITransport,
		CheckRedirect: outbound.NoRedirect,
	}
	publicDownloadClient = &http.Client{
		Timeout:       30 * time.Second,
		Transport:     publicAPITransport,
		CheckRedirect: outbound.CheckRedirect(outbound.Options{FollowRedirects: true}),
	}
	privateDownloadClient = &http.Client{
		Timeout:       30 * time.Second,
		Transport:     privateAPITransport,
		CheckRedirect: outbound.CheckRedirect(outbound.Options{AllowPrivate: true, FollowRedirects: true}),
	}
)

func (c *Canvas) allowPrivate() bool {
	if c == nil || c.d == nil || c.d.Settings == nil {
		return false
	}
	return Section.Of(c.d.Settings).AllowPrivateNetworks
}

func (c *Canvas) apiHTTPClient() *http.Client {
	if c.allowPrivate() {
		return privateAPIClient
	}
	return publicAPIClient
}

func (c *Canvas) downloadHTTPClient() *http.Client {
	if c.allowPrivate() {
		return privateDownloadClient
	}
	return publicDownloadClient
}

func (c *Canvas) registerHTTPClient() *http.Client {
	if rt := registerTransportOverride.Load(); rt != nil {
		return &http.Client{Timeout: 30 * time.Second, CheckRedirect: outbound.NoRedirect, Transport: *rt}
	}
	return c.apiHTTPClient()
}

type canvasTransport struct{ c *Canvas }

func (t canvasTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.c.allowPrivate() {
		return privateAPITransport.RoundTrip(req)
	}
	return publicAPITransport.RoundTrip(req)
}

// jwksHTTPClient evaluates allow_private_networks dynamically on every refresh
// and redirect hop so disabling private access takes effect without restarting
// cached JWKS refreshers.
func (c *Canvas) jwksHTTPClient() *http.Client {
	return &http.Client{
		Timeout:   15 * time.Second,
		Transport: canvasTransport{c: c},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return outbound.CheckRedirect(outbound.Options{
				AllowPrivate:    c.allowPrivate(),
				FollowRedirects: true,
				MaxRedirects:    5,
			})(req, via)
		},
	}
}
