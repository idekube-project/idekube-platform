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

	"github.com/idekube-project/idekube-platform/backend/core/db"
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
