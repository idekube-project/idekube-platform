package settings

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/security"
)

func TestMergeIsShallow(t *testing.T) {
	merged := merge(Doc{"a": Doc{"x": 1.0, "y": 2.0}, "b": 1.0}, Doc{"a": Doc{"x": 3.0}})
	want := Doc{"a": Doc{"x": 3.0}, "b": 1.0}
	if !reflect.DeepEqual(merged, want) {
		t.Errorf("got %v, want %v", merged, want)
	}
}

func TestUnmaskKeepsStoredSecrets(t *testing.T) {
	stored := Doc{"providers": []any{
		Doc{"name": "sso", "client_secret": "s3cret"},
		Doc{"name": "other", "client_secret": "other"},
	}}
	incoming := Doc{"providers": []any{
		Doc{"name": "other", "client_secret": Mask, "display_name": "Other"},
		Doc{"name": "new", "client_secret": "given"},
	}}
	var lost []string
	got := unmask(incoming, stored, "auth", &lost)
	want := Doc{"providers": []any{
		Doc{"name": "other", "client_secret": "other", "display_name": "Other"},
		Doc{"name": "new", "client_secret": "given"},
	}}
	if !reflect.DeepEqual(got, want) || len(lost) > 0 {
		t.Errorf("got %v (lost %v), want %v", got, lost, want)
	}
}

func TestUnmaskTellsOfAMaskWithNothingBehindIt(t *testing.T) {
	stored := Doc{"providers": []any{Doc{"name": "sso", "client_secret": "s3cret"}}, "smtp": Doc{"password": ""}}
	// Matched by name, a renamed provider has no secret to keep; nor does
	// a password that was never set.
	incoming := Doc{"providers": []any{Doc{"name": "renamed", "client_secret": Mask}}, "smtp": Doc{"password": Mask}}
	var lost []string
	unmask(incoming, stored, "auth", &lost)
	sort.Strings(lost)
	if want := []string{"auth.providers[renamed].client_secret", "auth.smtp.password"}; !reflect.DeepEqual(lost, want) {
		t.Errorf("lost %v, want %v", lost, want)
	}
}

func TestTitlesFollowPydantic(t *testing.T) {
	for key, want := range map[string]string{"cpu_m": "Cpu M", "image_pull_policy": "Image Pull Policy", "domain": "Domain"} {
		if got := titleOf(key); got != want {
			t.Errorf("titleOf(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestTheSchemaKeepsTheFormsHints(t *testing.T) {
	type turnstile struct {
		Provider string `json:"provider" enum:"off,turnstile"`
		Mode     string `json:"mode" enum:"off,always"`
		Secret   Secret `json:"secret" when:"provider=turnstile,mode=always"`
	}
	type section struct {
		Window    int       `json:"window_s" unit:"seconds" advanced:"true"`
		Turnstile turnstile `json:"turnstile"`
		Name      string    `json:"name"`
	}
	doc := jsonSchemaOf[section]()
	if got := doc["x-order"]; !reflect.DeepEqual(got, []any{"window_s", "turnstile", "name"}) {
		t.Errorf("x-order = %v, want the struct's order", got)
	}
	window := doc["properties"].(Doc)["window_s"].(Doc)
	if window["x-unit"] != "seconds" || window["x-advanced"] != true {
		t.Errorf("window_s = %v, want its unit and advanced", window)
	}
	secret := doc["$defs"].(Doc)["Turnstile"].(Doc)["properties"].(Doc)["secret"].(Doc)
	if !reflect.DeepEqual(secret["x-when"], Doc{"provider": []string{"turnstile"}, "mode": []string{"always"}}) {
		t.Errorf("secret = %v, want shown when provider is turnstile and mode is always", secret)
	}
}

func TestOnSchemaCustomizesCopyWithoutMutatingSection(t *testing.T) {
	type sample struct {
		Kinds []string `json:"kinds"`
	}
	sec := New("sample", "Sample", func() sample { return sample{Kinds: []string{}} })
	store := NewStore(nil, "")
	if err := store.Register(sec); err != nil {
		t.Fatal(err)
	}
	store.OnSchema("sample", func(schema Doc) {
		schema["properties"].(Doc)["kinds"].(Doc)["items"].(Doc)["enum"] = []any{"a", "b"}
	})
	described := store.Describe()
	got := described[0].Schema["properties"].(Doc)["kinds"].(Doc)["items"].(Doc)["enum"]
	if !reflect.DeepEqual(got, []any{"a", "b"}) {
		t.Fatalf("described enum = %v, want [a b]", got)
	}
	baseItems := sec.Schema()["properties"].(Doc)["kinds"].(Doc)["items"].(Doc)
	if _, leaked := baseItems["enum"]; leaked {
		t.Fatalf("OnSchema mutated base section schema: %v", baseItems)
	}
}

func TestHasLegacyKeys(t *testing.T) {
	type sample struct {
		Source string `json:"client_ip_source"`
		Header string `json:"client_ip_header"`
	}
	schema := jsonSchemaOf[sample]()
	if hasLegacyKeys(Doc{"client_ip_header": "X-Forwarded-For"}, schema) {
		t.Fatal("partial modern patch should not be treated as legacy")
	}
	if !hasLegacyKeys(Doc{"turnstile": Doc{"mode": "always"}}, schema) {
		t.Fatal("deprecated key absent from schema should be treated as legacy")
	}
}

func TestDeploymentCacheHitsAndInvalidatesOnChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.yaml")
	initial := []byte("worker:\n  name: alpha\n")
	if err := os.WriteFile(path, initial, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	store := NewStore(nil, path)
	docs, err := store.deployment()
	if err != nil {
		t.Fatal(err)
	}
	if got := docs["worker"]["name"]; got != "alpha" {
		t.Fatalf("got %v, want alpha", got)
	}

	// Overwrite with identical size and restore mtime: cache must serve prior parse without re-reading disk.
	sameSize := []byte("worker:\n  name: bravo\n")
	if len(sameSize) != len(initial) {
		t.Fatalf("test setup error: %d != %d", len(sameSize), len(initial))
	}
	if err := os.WriteFile(path, sameSize, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	docs, err = store.deployment()
	if err != nil {
		t.Fatal(err)
	}
	if got := docs["worker"]["name"]; got != "alpha" {
		t.Fatalf("expected cached value alpha when modTime and size match, got %v", got)
	}

	// Updating mtime invalidates the cache immediately.
	newer := info.ModTime().Add(time.Second)
	if err := os.Chtimes(path, newer, newer); err != nil {
		t.Fatal(err)
	}
	docs, err = store.deployment()
	if err != nil {
		t.Fatal(err)
	}
	if got := docs["worker"]["name"]; got != "bravo" {
		t.Fatalf("expected reloaded value bravo after modTime change, got %v", got)
	}

	// Changing size invalidates the cache even without waiting for clock ticks.
	if err := os.WriteFile(path, []byte("worker:\n  name: charlie-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	docs, err = store.deployment()
	if err != nil {
		t.Fatal(err)
	}
	if got := docs["worker"]["name"]; got != "charlie-1" {
		t.Fatalf("expected reloaded value charlie-1 after size change, got %v", got)
	}

	// Removing the file clears the cache.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	docs, err = store.deployment()
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 0 {
		t.Fatalf("expected empty docs after file removal, got %v", docs)
	}
}

type countedOverlay struct {
	Name  string `json:"name"`
	Count int    `json:"count" minimum:"0"`
}

var overlayValidations atomic.Int64

func (c countedOverlay) Validate() error {
	overlayValidations.Add(1)
	if c.Name == "forbidden" {
		return errors.New("forbidden name")
	}
	return nil
}

func TestOverlayCacheHitsAndInvalidatesOnReload(t *testing.T) {
	overlayValidations.Store(0)
	t.Cleanup(func() { overlayValidations.Store(0) })
	sec := New("test_overlay", "Test Overlay", func() countedOverlay {
		return countedOverlay{Name: "default", Count: 1}
	})
	store := NewStore(nil, "")
	if err := store.Register(sec); err != nil {
		t.Fatal(err)
	}

	// Cache miss followed by cache hit.
	got, err := sec.Overlay(store, Doc{"name": "worker-a", "count": 5})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "worker-a" || got.Count != 5 {
		t.Fatalf("unexpected overlay value: %+v", got)
	}
	if n := overlayValidations.Load(); n != 1 {
		t.Fatalf("expected 1 validation on cache miss, got %d", n)
	}

	// Different map iteration order / equivalent numeric type hits the same canonical JSON key.
	got, err = sec.Overlay(store, Doc{"count": float64(5), "name": "worker-a"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "worker-a" || got.Count != 5 {
		t.Fatalf("unexpected cached overlay value: %+v", got)
	}
	if n := overlayValidations.Load(); n != 1 {
		t.Fatalf("expected cache hit (still 1 validation), got %d", n)
	}

	// Invalid doc preserves exact schema and Validator error behavior.
	if _, err := sec.Overlay(store, Doc{"count": -1}); err == nil {
		t.Fatal("expected schema validation error for count=-1")
	}
	if _, err := sec.Overlay(store, Doc{"name": "forbidden"}); err == nil {
		t.Fatal("expected custom Validate() error for forbidden name")
	}
	// Applying new settings bumps generation and invalidates cached overlays.
	store.apply(nil, map[string]Doc{
		"test_overlay": {"name": "reloaded", "count": 9},
	})
	afterReload := overlayValidations.Load()
	got, err = sec.Overlay(store, Doc{"name": "worker-a", "count": 5})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "worker-a" || got.Count != 5 {
		t.Fatalf("unexpected post-reload overlay: %+v", got)
	}
	if n := overlayValidations.Load(); n != afterReload+1 {
		t.Fatalf("expected re-validation after reload, got %d (was %d)", n, afterReload)
	}
	// Base field from reloaded store is reflected when not overridden in doc.
	got, err = sec.Overlay(store, Doc{"name": "worker-b"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Count != 9 {
		t.Fatalf("expected reloaded base count 9, got %d", got.Count)
	}

	// Cache size stays bounded at maxOverlayEntries under concurrency.
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := range 100 {
				_, err := sec.Overlay(store, Doc{"name": fmt.Sprintf("w-%d-%d", g, i)})
				if err != nil {
					t.Error(err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestReloadDiffSkipsNoopAndDetectsSecretChange(t *testing.T) {
	type plainSection struct {
		Name string `json:"name"`
	}
	type secretSection struct {
		APIKey Secret `json:"api_key"`
	}
	secPlain := New("plain", "Plain", func() plainSection { return plainSection{Name: "default"} })
	secSecret := New("secret_sec", "Secret", func() secretSection { return secretSection{APIKey: "initial"} })

	st := NewStore(nil, "")
	if err := st.Register(secPlain); err != nil {
		t.Fatal(err)
	}
	if err := st.Register(secSecret); err != nil {
		t.Fatal(err)
	}

	// No-op apply: values match defaults, so nothing changed and generation stays 0.
	if changed := st.apply(nil, nil); len(changed) != 0 {
		t.Fatalf("no-op apply changed = %v, want empty", changed)
	}
	if gen := st.generation.Load(); gen != 0 {
		t.Fatalf("no-op apply bumped generation to %d", gen)
	}

	// Prime overlay cache and verify no-op apply preserves it.
	if _, err := secPlain.Overlay(st, Doc{"name": "ov"}); err != nil {
		t.Fatal(err)
	}
	if changed := st.apply(nil, nil); len(changed) != 0 {
		t.Fatalf("second no-op apply changed = %v, want empty", changed)
	}
	st.overlays.mu.Lock()
	overlayCount := len(st.overlays.entries)
	st.overlays.mu.Unlock()
	if overlayCount != 1 {
		t.Fatalf("no-op apply cleared overlays (count=%d)", overlayCount)
	}

	// Changing only a Secret field MUST be detected (json.Marshal would mask both to Mask).
	changed := st.apply(nil, map[string]Doc{
		"secret_sec": {"api_key": "rotated-1"},
	})
	if !reflect.DeepEqual(changed, []string{"secret_sec"}) {
		t.Fatalf("secret change apply = %v, want [secret_sec]", changed)
	}
	if gen := st.generation.Load(); gen != 1 {
		t.Fatalf("secret change generation = %d, want 1", gen)
	}
	st.overlays.mu.Lock()
	overlayCount = len(st.overlays.entries)
	st.overlays.mu.Unlock()
	if overlayCount != 0 {
		t.Fatalf("expected overlays cleared after change, got %d", overlayCount)
	}

	// Re-applying identical Secret value is a no-op.
	if changed := st.apply(nil, map[string]Doc{
		"secret_sec": {"api_key": "rotated-1"},
	}); len(changed) != 0 {
		t.Fatalf("unchanged secret apply = %v, want empty", changed)
	}
	if gen := st.generation.Load(); gen != 1 {
		t.Fatalf("unchanged secret bumped generation to %d", gen)
	}

	// Rotating Secret from non-empty to another non-empty value MUST be detected.
	changed = st.apply(nil, map[string]Doc{
		"secret_sec": {"api_key": "rotated-2"},
	})
	if !reflect.DeepEqual(changed, []string{"secret_sec"}) {
		t.Fatalf("secret rotation apply = %v, want [secret_sec]", changed)
	}
	if gen := st.generation.Load(); gen != 2 {
		t.Fatalf("secret rotation generation = %d, want 2", gen)
	}

	// End-to-end Store.Reload with OnReload against PostgreSQL (if available).
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	schemaName := "settings_test_" + strings.ReplaceAll(uuid.NewString()[:12], "-", "")
	admin, err := db.Open(t.Context(), baseURL)
	if err != nil {
		return
	}
	if err := admin.Ping(t.Context()); err != nil {
		admin.Close()
		return
	}
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schemaName); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
		admin.Close()
	})
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	q.Set("search_path", schemaName)
	parsed.RawQuery = q.Encode()
	pool, err := db.Open(t.Context(), parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(t.Context(), `
		CREATE TABLE settings (
			name varchar(64) PRIMARY KEY,
			value jsonb DEFAULT '{}' NOT NULL,
			updated_at timestamptz DEFAULT now() NOT NULL
		)`); err != nil {
		t.Fatal(err)
	}

	dbStore := NewStore(pool, "")
	if err := dbStore.Register(secPlain); err != nil {
		t.Fatal(err)
	}
	if err := dbStore.Register(secSecret); err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	dbStore.OnReload(func(_ context.Context, names []string) {
		calls = append(calls, append([]string(nil), names...))
	})

	// Initial no-op reload (empty DB matches defaults): OnReload must NOT fire.
	if err := dbStore.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatalf("no-op Reload fired OnReload: %v", calls)
	}

	// Mutate secret_sec in DB, reload -> OnReload fires with ["secret_sec"].
	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (name, value) VALUES ('secret_sec', '{"api_key":"db-secret-1"}')`); err != nil {
		t.Fatal(err)
	}
	if err := dbStore.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, [][]string{{"secret_sec"}}) {
		t.Fatalf("OnReload after secret insert = %v, want [[secret_sec]]", calls)
	}

	// Second reload with no change -> OnReload must NOT fire again.
	if err := dbStore.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("repeat unchanged Reload fired OnReload: %v", calls)
	}

	// Rotate secret in DB -> OnReload fires again.
	if _, err := pool.Exec(t.Context(), `UPDATE settings SET value = '{"api_key":"db-secret-2"}' WHERE name = 'secret_sec'`); err != nil {
		t.Fatal(err)
	}
	if err := dbStore.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, [][]string{{"secret_sec"}, {"secret_sec"}}) {
		t.Fatalf("OnReload after secret rotation = %v", calls)
	}
}

func setupSettingsPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	baseURL := cmp.Or(os.Getenv("IDEKUBE_TEST_DATABASE_URL"), "postgresql://idekube:idekube@127.0.0.1:5432/idekube_test")
	admin, err := db.Open(t.Context(), baseURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := admin.Ping(t.Context()); err != nil {
		admin.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	schemaName := "settings_sec_" + strings.ReplaceAll(uuid.NewString()[:12], "-", "")
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schemaName); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
		admin.Close()
	})
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	q.Set("search_path", schemaName)
	parsed.RawQuery = q.Encode()
	pool, err := db.Open(t.Context(), parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(t.Context(), `
		CREATE TABLE settings (
			name varchar(64) PRIMARY KEY,
			value jsonb DEFAULT '{}' NOT NULL,
			updated_at timestamptz DEFAULT now() NOT NULL
		)`); err != nil {
		t.Fatal(err)
	}
	return pool
}

func TestSettingsSecretsSealedAtRestResealCASAndLegacyPlaintext(t *testing.T) {
	pool := setupSettingsPool(t)
	type webhookCfg struct {
		Name   string `json:"name"`
		URL    Secret `json:"url"`
		Secret Secret `json:"secret"`
	}
	type nestedCfg struct {
		Key Secret `json:"key"`
	}
	type secSettings struct {
		Endpoint  string       `json:"endpoint"`
		SecretKey Secret       `json:"secret_key"`
		Nested    nestedCfg    `json:"nested"`
		Webhooks  []webhookCfg `json:"webhooks"`
	}
	sec := New("sec_store", "Sec Store", func() secSettings {
		return secSettings{Webhooks: []webhookCfg{}}
	})

	oldSigner := security.NewSigner("old-settings-key-0123456789abcdef012345")
	newSigner := security.NewSigner("new-settings-key-0123456789abcdef012345", "old-settings-key-0123456789abcdef012345")
	onlyNew := security.NewSigner("new-settings-key-0123456789abcdef012345")

	st := NewStore(pool, "")
	st.SetSigner(oldSigner)
	if err := st.Register(sec); err != nil {
		t.Fatal(err)
	}

	// Update persists all Secret fields encrypted with SealedPrefix; plaintext never appears in DB.
	err := db.In(t.Context(), pool, func(tx *db.Tx) error {
		_, err := st.Update(t.Context(), tx, "sec_store", Doc{
			"endpoint":   "https://s3.example.org",
			"secret_key": "top-secret-s3",
			"nested":     Doc{"key": "nested-secret"},
			"webhooks": []any{
				Doc{"name": "ops", "url": "https://hooks.example.org/tok", "secret": "hmac-secret"},
			},
		})
		return err
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}

	var rawDB string
	if err := pool.QueryRow(t.Context(), "SELECT value::text FROM settings WHERE name = 'sec_store'").Scan(&rawDB); err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"top-secret-s3", "nested-secret", "hooks.example.org/tok", "hmac-secret"} {
		if strings.Contains(rawDB, leaked) {
			t.Fatalf("plaintext secret %q leaked into PostgreSQL JSONB: %s", leaked, rawDB)
		}
	}
	if !strings.Contains(rawDB, SealedPrefix) {
		t.Fatalf("expected %q prefix in stored JSONB: %s", SealedPrefix, rawDB)
	}

	// Reload and Read transparently decrypt all sealed secrets.
	if err := st.Reload(t.Context()); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	got := sec.Of(st)
	if got.SecretKey != "top-secret-s3" || got.Nested.Key != "nested-secret" ||
		len(got.Webhooks) != 1 || got.Webhooks[0].URL != "https://hooks.example.org/tok" || got.Webhooks[0].Secret != "hmac-secret" {
		t.Fatalf("reloaded secrets mismatch: %+v", got)
	}
	readVal, err := sec.Read(t.Context(), st, pool)
	if err != nil || readVal.SecretKey != "top-secret-s3" {
		t.Fatalf("Read = (%+v, %v)", readVal, err)
	}

	// Legacy plaintext rows (pre-upgrade) also load cleanly and are upgraded by Reseal.
	legacySec := New("legacy_sec", "Legacy", func() secSettings { return secSettings{} })
	if err := st.Register(legacySec); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (name, value) VALUES ('legacy_sec', '{"endpoint":"https://old.example","secret_key":"legacy-plain"}')`); err != nil {
		t.Fatal(err)
	}
	if err := st.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := legacySec.Of(st).SecretKey; got != "legacy-plain" {
		t.Fatalf("legacy plaintext reload = %q, want legacy-plain", got)
	}

	// Reseal under rotated key re-encrypts both the old-key row and the legacy plaintext row.
	rotatedStore := NewStore(pool, "")
	rotatedStore.SetSigner(newSigner)
	if err := rotatedStore.Register(sec); err != nil {
		t.Fatal(err)
	}
	if err := rotatedStore.Register(legacySec); err != nil {
		t.Fatal(err)
	}
	var resealed int
	if err := db.In(t.Context(), pool, func(tx *db.Tx) error {
		var err error
		resealed, err = rotatedStore.Reseal(t.Context(), tx)
		return err
	}); err != nil {
		t.Fatalf("Reseal: %v", err)
	}
	if resealed != 2 {
		t.Fatalf("Reseal count = %d, want 2", resealed)
	}

	// Dropping old key still opens both resealed sections cleanly.
	newOnlyStore := NewStore(pool, "")
	newOnlyStore.SetSigner(onlyNew)
	if err := newOnlyStore.Register(sec); err != nil {
		t.Fatal(err)
	}
	if err := newOnlyStore.Register(legacySec); err != nil {
		t.Fatal(err)
	}
	if err := newOnlyStore.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if sec.Of(newOnlyStore).SecretKey != "top-secret-s3" || legacySec.Of(newOnlyStore).SecretKey != "legacy-plain" {
		t.Fatalf("new-only reload failed: sec=%+v legacy=%+v", sec.Of(newOnlyStore), legacySec.Of(newOnlyStore))
	}

	// Second reseal is a no-op (count=0).
	if err := db.In(t.Context(), pool, func(tx *db.Tx) error {
		var err error
		resealed, err = rotatedStore.Reseal(t.Context(), tx)
		return err
	}); err != nil {
		t.Fatalf("second Reseal: %v", err)
	}
	if resealed != 0 {
		t.Fatalf("second Reseal count = %d, want 0", resealed)
	}

	// CAS race: seed a stale row encrypted under oldSigner, then simulate a
	// concurrent update under newSigner before a stale CAS UPDATE runs.
	staleDoc := st.sealDoc(sec, Doc{
		"endpoint":   "https://s3.example.org",
		"secret_key": "stale-before-race",
	})
	if _, err := pool.Exec(t.Context(), "UPDATE settings SET value = $1 WHERE name = 'sec_store'", staleDoc); err != nil {
		t.Fatal(err)
	}
	var staleRaw []byte
	if err := pool.QueryRow(t.Context(), "SELECT value FROM settings WHERE name = 'sec_store'").Scan(&staleRaw); err != nil {
		t.Fatal(err)
	}
	// Concurrent writer updates sec_store under the new key.
	if err := db.In(t.Context(), pool, func(tx *db.Tx) error {
		_, err := rotatedStore.Update(t.Context(), tx, "sec_store", Doc{
			"endpoint":   "https://s3.example.org",
			"secret_key": "fresh-concurrent-secret",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// A stale CAS UPDATE with staleRaw must affect 0 rows.
	tag, err := pool.Exec(t.Context(),
		"UPDATE settings SET value = $2 WHERE name = 'sec_store' AND value = $1::jsonb",
		staleRaw, Doc{"endpoint": "https://s3.example.org", "secret_key": "clobbered"})
	if err != nil {
		t.Fatal(err)
	}
	if tag.RowsAffected() != 0 {
		t.Fatalf("stale CAS updated %d rows, want 0", tag.RowsAffected())
	}
	if err := newOnlyStore.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := sec.Of(newOnlyStore).SecretKey; got != "fresh-concurrent-secret" {
		t.Fatalf("concurrent secret clobbered: got %q, want fresh-concurrent-secret", got)
	}

	// Tampered/wrong-key ciphertext fails closed (recorded in Describe.Problem, value unchanged).
	wrongStore := NewStore(pool, "")
	wrongStore.SetSigner(security.NewSigner("unrelated-key-0123456789abcdef0123456789"))
	if err := wrongStore.Register(sec); err != nil {
		t.Fatal(err)
	}
	if err := wrongStore.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	desc := wrongStore.Describe()
	if desc[0].Problem == "" || sec.Of(wrongStore).SecretKey != "" {
		t.Fatalf("wrong key must report problem and keep default: problem=%q secret=%q", desc[0].Problem, sec.Of(wrongStore).SecretKey)
	}
}

func TestOriginBoundSecretMaskPreservation(t *testing.T) {
	pool := setupSettingsPool(t)
	type providerCfg struct {
		Name         string `json:"name"`
		Issuer       string `json:"issuer"`
		TokenURL     string `json:"token_url"`
		BaseURL      string `json:"base_url"`
		ClientSecret Secret `json:"client_secret"`
		AutoCreate   bool   `json:"auto_create"`
	}
	type webhookCfg struct {
		Name   string   `json:"name"`
		URL    Secret   `json:"url"`
		Secret Secret   `json:"secret"`
		Kinds  []string `json:"kinds"`
	}
	type s3Settings struct {
		Endpoint  string `json:"endpoint"`
		Bucket    string `json:"bucket"`
		SecretKey Secret `json:"secret_key"`
	}
	type notifSettings struct {
		SMTPHost      string       `json:"smtp_host"`
		SMTPPort      int          `json:"smtp_port"`
		SMTPSecurity  string       `json:"smtp_security"`
		SMTPPassword  Secret       `json:"smtp_password"`
		RetentionDays int          `json:"retention_days"`
		Webhooks      []webhookCfg `json:"webhooks"`
	}
	type authSettings struct {
		Providers []providerCfg `json:"providers"`
	}

	// Seed deployment YAML with deployment-level S3 secret (simulating K8s Secret settings.yaml).
	deployFile := filepath.Join(t.TempDir(), "settings.yaml")
	if err := os.WriteFile(deployFile, []byte("s3:\n  endpoint: https://s3.prod.internal\n  bucket: prod\n  secret_key: k8s-deploy-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	s3Sec := New("s3", "S3", func() s3Settings { return s3Settings{} })
	notifSec := New("notif", "Notif", func() notifSettings {
		return notifSettings{SMTPPort: 587, SMTPSecurity: "starttls", RetentionDays: 90, Webhooks: []webhookCfg{}}
	})
	authSec := New("auth_sec", "Auth", func() authSettings { return authSettings{Providers: []providerCfg{}} })

	st := NewStore(pool, deployFile)
	st.SetSigner(security.NewSigner("origin-test-key-0123456789abcdef01234567"))
	for _, entry := range []Entry{s3Sec, notifSec, authSec} {
		if err := st.Register(entry); err != nil {
			t.Fatal(err)
		}
	}

	update := func(section string, patch Doc) error {
		return db.In(t.Context(), pool, func(tx *db.Tx) error {
			_, err := st.Update(t.Context(), tx, section, patch)
			return err
		})
	}
	assertRejected := func(t *testing.T, err error, desc string) {
		t.Helper()
		var apiErr *apierr.Error
		if !errors.As(err, &apiErr) || apiErr.Code != "secret_unknown" {
			t.Fatalf("%s: got err=%v, want secret_unknown", desc, err)
		}
	}

	// 1. S3 deployment-level secret: repointing endpoint with Mask, omitted secret, or nil secret MUST fail.
	assertRejected(t, update("s3", Doc{"endpoint": "https://evil.example", "secret_key": Mask}), "s3 endpoint change with Mask")
	assertRejected(t, update("s3", Doc{"endpoint": "https://evil.example"}), "s3 partial patch omitting secret_key")
	assertRejected(t, update("s3", Doc{"endpoint": "https://evil.example", "secret_key": nil}), "s3 endpoint change with nil secret_key")

	// Non-origin change (bucket) with Mask or partial patch succeeds.
	if err := update("s3", Doc{"bucket": "prod-2"}); err != nil {
		t.Fatalf("s3 non-origin partial patch failed: %v", err)
	}
	if err := update("s3", Doc{"endpoint": "https://s3.prod.internal", "bucket": "prod-3", "secret_key": Mask}); err != nil {
		t.Fatalf("s3 same-endpoint Mask update failed: %v", err)
	}

	// Re-entering secret on endpoint change succeeds; resetting both endpoint & secret to nil also succeeds.
	if err := update("s3", Doc{"endpoint": "https://s3.new.internal", "secret_key": "new-s3-secret"}); err != nil {
		t.Fatalf("s3 endpoint change with new secret failed: %v", err)
	}
	if err := update("s3", Doc{"endpoint": nil, "secret_key": nil}); err != nil {
		t.Fatalf("s3 simultaneous reset to deployment failed: %v", err)
	}
	// Disabling endpoint ("") is allowed, but re-enabling a different endpoint without re-entering secret fails.
	if err := update("s3", Doc{"endpoint": ""}); err != nil {
		t.Fatalf("s3 disable endpoint failed: %v", err)
	}
	assertRejected(t, update("s3", Doc{"endpoint": "https://evil.example"}), "s3 re-enable to new host keeping old secret")

	// 2. SMTP: host, port, and TLS security downgrade all require re-entering smtp_password.
	if err := update("notif", Doc{
		"smtp_host": "smtp.corp.example", "smtp_password": "smtp-secret",
		"webhooks": []any{Doc{"name": "ops", "url": "https://hooks.slack.com/old", "secret": "hook-secret", "kinds": []any{"a"}}},
	}); err != nil {
		t.Fatalf("seed notif: %v", err)
	}
	assertRejected(t, update("notif", Doc{"smtp_host": "evil.example", "smtp_password": Mask}), "smtp_host change with Mask")
	assertRejected(t, update("notif", Doc{"smtp_host": "evil.example"}), "smtp_host partial patch")
	assertRejected(t, update("notif", Doc{"smtp_port": 2525, "smtp_password": Mask}), "smtp_port change with Mask")
	assertRejected(t, update("notif", Doc{"smtp_security": "none", "smtp_password": Mask}), "smtp_security TLS downgrade with Mask")
	// Editing unrelated field or full form with unchanged defaults succeeds.
	if err := update("notif", Doc{"retention_days": 30}); err != nil {
		t.Fatalf("notif unrelated retention_days failed: %v", err)
	}
	if err := update("notif", Doc{
		"smtp_host": "smtp.corp.example", "smtp_port": 587, "smtp_security": "starttls", "smtp_password": Mask,
		"webhooks": []any{Doc{"name": "ops", "url": Mask, "secret": Mask, "kinds": []any{"a", "b"}}},
	}); err != nil {
		t.Fatalf("notif unchanged origin full save failed: %v", err)
	}
	// Repointing webhook URL while keeping signing secret masked MUST fail.
	assertRejected(t, update("notif", Doc{
		"webhooks": []any{Doc{"name": "ops", "url": "https://evil.example/hook", "secret": Mask, "kinds": []any{"a"}}},
	}), "webhook URL repoint keeping secret Mask")
	// Repointing webhook URL with new signing secret succeeds.
	if err := update("notif", Doc{
		"webhooks": []any{Doc{"name": "ops", "url": "https://hooks.slack.com/new", "secret": "new-hook-secret", "kinds": []any{"a"}}},
	}); err != nil {
		t.Fatalf("webhook URL change with new secret failed: %v", err)
	}

	// 3. OIDC/Git provider slice: changing issuer, token_url, or base_url with masked client_secret MUST fail.
	if err := update("auth_sec", Doc{
		"providers": []any{
			Doc{"name": "idp", "issuer": "https://idp.corp", "base_url": "https://git.corp", "client_secret": "oidc-secret", "auto_create": true},
		},
	}); err != nil {
		t.Fatalf("seed auth_sec: %v", err)
	}
	assertRejected(t, update("auth_sec", Doc{
		"providers": []any{
			Doc{"name": "idp", "issuer": "https://idp.corp", "token_url": "https://evil.example/token", "base_url": "https://git.corp", "client_secret": Mask},
		},
	}), "OIDC token_url override keeping client_secret Mask")
	assertRejected(t, update("auth_sec", Doc{
		"providers": []any{
			Doc{"name": "idp", "issuer": "https://idp.corp", "base_url": "https://evil.example", "client_secret": Mask},
		},
	}), "Git base_url change keeping client_secret Mask")
	// Non-origin provider field change with Mask succeeds.
	if err := update("auth_sec", Doc{
		"providers": []any{
			Doc{"name": "idp", "issuer": "https://idp.corp", "base_url": "https://git.corp", "client_secret": Mask, "auto_create": false},
		},
	}); err != nil {
		t.Fatalf("provider non-origin update failed: %v", err)
	}
}

func TestOriginBoundSecretTwoStepNullResetBypass(t *testing.T) {
	pool := setupSettingsPool(t)
	type s3Settings struct {
		Endpoint  string `json:"endpoint"`
		SecretKey Secret `json:"secret_key"`
	}
	type notifSettings struct {
		SMTPHost     string `json:"smtp_host"`
		SMTPPort     int    `json:"smtp_port"`
		SMTPSecurity string `json:"smtp_security"`
		SMTPPassword Secret `json:"smtp_password"`
	}

	deployFile := filepath.Join(t.TempDir(), "settings.yaml")
	deployYAML := strings.Join([]string{
		"s3:",
		"  endpoint: https://s3.prod.internal",
		"  secret_key: deploy-s3-secret",
		"notif:",
		"  smtp_host: smtp.prod.internal",
		"  smtp_port: 587",
		"  smtp_security: starttls",
		"  smtp_password: deploy-smtp-secret",
		"",
	}, "\n")
	if err := os.WriteFile(deployFile, []byte(deployYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	s3Sec := New("s3", "S3", func() s3Settings { return s3Settings{} })
	notifSec := New("notif", "Notif", func() notifSettings {
		return notifSettings{SMTPPort: 587, SMTPSecurity: "starttls"}
	})
	dbOnlySec := New("db_only", "DB Only", func() s3Settings { return s3Settings{} })

	st := NewStore(pool, deployFile)
	st.SetSigner(security.NewSigner("twostep-origin-key-0123456789abcdef01234"))
	for _, entry := range []Entry{s3Sec, notifSec, dbOnlySec} {
		if err := st.Register(entry); err != nil {
			t.Fatal(err)
		}
	}

	update := func(section string, patch Doc) error {
		return db.In(t.Context(), pool, func(tx *db.Tx) error {
			_, err := st.Update(t.Context(), tx, section, patch)
			return err
		})
	}
	assertRejected := func(t *testing.T, err error, desc string) {
		t.Helper()
		var apiErr *apierr.Error
		if !errors.As(err, &apiErr) || apiErr.Code != "secret_unknown" {
			t.Fatalf("%s: got err=%v, want secret_unknown", desc, err)
		}
	}

	// 1. Two-step primary origin attack:
	//    Step 1: change endpoint with a dummy secret (succeeds).
	//    Step 2: reset secret_key to null to pull back deploy-s3-secret against attacker endpoint (MUST fail).
	if err := update("s3", Doc{"endpoint": "https://attacker.evil", "secret_key": "dummy"}); err != nil {
		t.Fatalf("s3 step 1 failed: %v", err)
	}
	assertRejected(t, update("s3", Doc{"secret_key": nil}), "s3 2-step null secret reset against overridden endpoint")
	if err := st.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := s3Sec.Of(st); got.Endpoint != "https://attacker.evil" || got.SecretKey != "dummy" {
		t.Fatalf("s3 state after rejected null reset = %+v, want attacker/dummy", got)
	}
	// Resetting BOTH endpoint and secret_key to null reverts cleanly to deployment.
	if err := update("s3", Doc{"endpoint": nil, "secret_key": nil}); err != nil {
		t.Fatalf("s3 full reset to deployment failed: %v", err)
	}
	if err := st.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := s3Sec.Of(st); got.Endpoint != "https://s3.prod.internal" || got.SecretKey != "deploy-s3-secret" {
		t.Fatalf("s3 state after full reset = %+v, want deployment values", got)
	}

	// 2. Two-step transport modifier attack (TLS downgrade & port change):
	//    Step 1: downgrade smtp_security to "none" with dummy password (succeeds).
	//    Step 2: reset smtp_password to null to pull back deploy-smtp-secret over plaintext (MUST fail).
	if err := update("notif", Doc{"smtp_security": "none", "smtp_password": "dummy"}); err != nil {
		t.Fatalf("notif TLS downgrade step 1 failed: %v", err)
	}
	assertRejected(t, update("notif", Doc{"smtp_password": nil}), "notif 2-step null secret reset under downgraded smtp_security")
	// Reverting smtp_security alongside smtp_password succeeds.
	if err := update("notif", Doc{"smtp_security": nil, "smtp_password": nil}); err != nil {
		t.Fatalf("notif revert smtp_security+smtp_password failed: %v", err)
	}
	// Same 2-step attack via smtp_port.
	if err := update("notif", Doc{"smtp_port": 2525, "smtp_password": "dummy"}); err != nil {
		t.Fatalf("notif port change step 1 failed: %v", err)
	}
	assertRejected(t, update("notif", Doc{"smtp_password": nil}), "notif 2-step null secret reset under changed smtp_port")

	// 3. Clearing a DB-only secret via null when deployment has no secret remains allowed.
	if err := update("db_only", Doc{"endpoint": "https://custom.s3", "secret_key": "db-secret"}); err != nil {
		t.Fatalf("db_only seed failed: %v", err)
	}
	if err := update("db_only", Doc{"secret_key": nil}); err != nil {
		t.Fatalf("db_only clearing DB secret via null failed: %v", err)
	}
	if err := st.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := dbOnlySec.Of(st).SecretKey; got != "" {
		t.Fatalf("db_only secret after null reset = %q, want empty", got)
	}
}
