package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"golang.org/x/sync/singleflight"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/config"
	"github.com/idekube-project/idekube-platform/backend/core/db"
)

const (
	metaTTL         = 10 * time.Second
	metaLoadTimeout = 10 * time.Second
)

// Meta is everything the UI needs before anyone is signed in: the version,
// the plugins that are on, and what each module that runs tells, under its
// name.
type Meta map[string]any

func (Meta) Schema(huma.Registry) *huma.Schema { return api.Ref("Meta") }

type metaEntry struct {
	meta    Meta
	etag    string
	expires time.Time
}

type metaCache struct {
	mu      sync.RWMutex
	entry   *metaEntry
	version uint64
	group   singleflight.Group
	ttl     time.Duration
	now     func() time.Time
	load    func(ctx context.Context) (Meta, error)
}

func newMetaCache(ttl time.Duration, load func(ctx context.Context) (Meta, error)) *metaCache {
	return &metaCache{ttl: ttl, now: time.Now, load: load}
}

func (c *metaCache) get(ctx context.Context) (*metaEntry, error) {
	c.mu.RLock()
	entry := c.entry
	c.mu.RUnlock()
	if entry != nil && c.now().Before(entry.expires) {
		return entry, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	v, err, _ := c.group.Do("meta", func() (any, error) {
		c.mu.RLock()
		current := c.entry
		ver := c.version
		c.mu.RUnlock()
		if current != nil && c.now().Before(current.expires) {
			return current, nil
		}
		lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), metaLoadTimeout)
		defer cancel()
		meta, err := c.load(lctx)
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(meta)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(raw)
		fresh := &metaEntry{
			meta:    meta,
			etag:    fmt.Sprintf("W/%q", hex.EncodeToString(sum[:8])),
			expires: c.now().Add(c.ttl),
		}
		c.mu.Lock()
		if c.version == ver {
			c.entry = fresh
		}
		c.mu.Unlock()
		return fresh, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*metaEntry), nil
}

func (c *metaCache) invalidate() {
	c.mu.Lock()
	c.entry = nil
	c.version++
	c.mu.Unlock()
	c.group.Forget("meta")
}

// etagMatches checks an If-None-Match header against etag using HTTP weak
// comparison (RFC 9110 §13.1.2).
func etagMatches(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	if header == "*" {
		return true
	}
	target := strings.TrimPrefix(etag, "W/")
	for part := range strings.SplitSeq(header, ",") {
		candidate := strings.TrimSpace(part)
		if candidate == "*" {
			return true
		}
		if strings.TrimPrefix(candidate, "W/") == target {
			return true
		}
	}
	return false
}

type metaLoadKey struct{}

type metaLoad struct {
	meta Meta
	err  error
}

// meta serves what the modules tell the UI; a plugin's part only while it is on.
func (app *App) meta() {
	plugins := app.Deps.Plugins
	parts := map[string]reflect.Type{"version": reflect.TypeFor[string](), "plugins": reflect.TypeFor[[]string]()}
	required := []string{"version", "plugins"}
	for _, m := range app.Modules {
		if m.Public == nil {
			continue
		}
		parts[m.Name] = m.Public.Type
		if m.Plugin == nil {
			required = append(required, m.Name)
		}
	}
	app.API.Object("Meta", "Everything the UI needs before anyone is signed in.", parts, required...)
	app.metaCache = newMetaCache(metaTTL, func(ctx context.Context) (Meta, error) {
		on := []string{}
		for _, name := range plugins.Names() {
			if plugins.On(name) {
				on = append(on, name)
			}
		}
		tx := db.BeginRead(app.Deps.Pool, app.readPool())
		defer tx.Rollback(ctx)
		out := Meta{"version": config.Version, "plugins": on}
		for _, m := range app.Modules {
			if m.Public == nil || !plugins.On(m.Name) {
				continue
			}
			part, err := m.Public.Get(ctx, tx)
			if err != nil {
				return nil, err
			}
			out[m.Name] = part
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		return out, nil
	})
	op := api.Operation(http.MethodGet, "/v1/meta", "get_meta", "system")
	op.Description = "Everything the UI needs before anyone is signed in: what each module that runs tells, under its name."
	op.Middlewares = append(op.Middlewares, func(hctx huma.Context, next func(huma.Context)) {
		entry, err := app.metaCache.get(hctx.Context())
		if err != nil {
			next(huma.WithValue(hctx, metaLoadKey{}, metaLoad{err: err}))
			return
		}
		hctx.SetHeader("ETag", entry.etag)
		if etagMatches(hctx.Header("If-None-Match"), entry.etag) {
			hctx.SetStatus(http.StatusNotModified)
			return
		}
		next(huma.WithValue(hctx, metaLoadKey{}, metaLoad{meta: entry.meta}))
	})
	api.Register(app.API, op, api.Public, func(ctx context.Context, _ *api.Request, _ *struct{}) (*api.Body[Meta], error) {
		if loaded, ok := ctx.Value(metaLoadKey{}).(metaLoad); ok {
			if loaded.err != nil {
				return nil, loaded.err
			}
			return api.Reply(loaded.meta), nil
		}
		entry, err := app.metaCache.get(ctx)
		if err != nil {
			return nil, err
		}
		return api.Reply(entry.meta), nil
	})
	app.openAPIRoute()
}

// openAPIRoute serves the assembled OpenAPI document under /v1/openapi.json so
// installations whose ingress forwards only /v1 expose the contract too.
func (app *App) openAPIRoute() {
	type rendered struct {
		body []byte
		etag string
	}
	build := sync.OnceValues(func() (rendered, error) {
		raw, err := json.Marshal(app.API.OpenAPI())
		if err != nil {
			return rendered{}, err
		}
		var document any
		if err := json.Unmarshal(raw, &document); err != nil {
			return rendered{}, err
		}
		sorted, err := json.MarshalIndent(document, "", "  ")
		if err != nil {
			return rendered{}, err
		}
		sorted = append(sorted, '\n')
		sum := sha256.Sum256(sorted)
		return rendered{body: sorted, etag: fmt.Sprintf("W/%q", hex.EncodeToString(sum[:8]))}, nil
	})
	app.API.Mux.HandleFunc("GET /v1/openapi.json", func(w http.ResponseWriter, r *http.Request) {
		defer boundRawHandler(w)()
		doc, err := build()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, no-cache")
		w.Header().Set("ETag", doc.etag)
		if etagMatches(r.Header.Get("If-None-Match"), doc.etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write(doc.body)
	})
}

func (app *App) invalidateMeta() {
	if app.metaCache != nil {
		app.metaCache.invalidate()
	}
}
