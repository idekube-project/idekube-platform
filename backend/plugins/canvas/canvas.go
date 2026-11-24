// Package canvas is the plugin that connects the platform to Canvas, and to
// any LMS that speaks LTI 1.3: a teacher places an activity in a course,
// with the course files it starts from; a student who opens it lands in the
// platform and, signed in there and connected, works in a workspace that has
// those files.
//
// A course is a team. Its instructors administer it and may help in their
// learners' workspaces; its quota grows with the number of learners.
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

	"github.com/idekube-project/idekube-platform/backend/core/authz"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/core/plugin"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
	"github.com/idekube-project/idekube-platform/backend/modules"
	"github.com/idekube-project/idekube-platform/backend/plugins/canvas/store"
)

const (
	Name   = "canvas"
	Manage = "canvas:manage"
)

type Settings struct {
	MaxFilesMB int `json:"max_files_mb" unit:"mebibytes" minimum:"1" maximum:"10240" doc:"The course files of an activity may add up to this much."`
}

var Section = settings.New("canvas", "Canvas", func() Settings { return Settings{MaxFilesMB: 200} })

//go:embed migrations/*.sql
var migrations embed.FS

type Canvas struct {
	d *module.Deps
	p *modules.Platform
	// The keys of each platform, fetched from its JWKS and kept fresh.
	mu       sync.Mutex
	verifier map[string]keyfunc.Keyfunc
	ctx      context.Context
	stop     context.CancelFunc
}

func New(d *module.Deps, p *modules.Platform) *module.Module {
	ctx, stop := context.WithCancel(context.Background())
	c := &Canvas{d: d, p: p, verifier: map[string]keyfunc.Keyfunc{}, ctx: ctx, stop: stop}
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
		Grants:      map[string][]string{"admin": {Manage}},
		Setup:       c.setup,
		Stop:        func(context.Context) { stop() },
		Jobs:        []jobs.Kind{{Name: "canvas.snapshot", Run: c.snapshot, Timeout: 30 * time.Minute}},
	}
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
	defer c.mu.Unlock()
	if k, ok := c.verifier[url]; ok {
		return k, nil
	}
	k, err := keyfunc.NewDefaultCtx(c.ctx, []string{url})
	if err != nil {
		return nil, err
	}
	c.verifier[url] = k
	return k, nil
}

var client = &http.Client{Timeout: 30 * time.Second}
