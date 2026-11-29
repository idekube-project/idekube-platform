// Package settings holds runtime settings: typed sections, layered and hot-reloaded.
//
// A module declares a Section. Its effective value is, from weakest to
// strongest: the defaults in code, the deployment's settings file, and the
// overrides operators make through the API, which are stored in PostgreSQL.
// Each replica keeps a validated in-memory copy that is refreshed when another
// replica publishes a change, and periodically in case the message was lost.
package settings

import (
	"container/list"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"sigs.k8s.io/yaml"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/schema"
	"github.com/idekube-project/idekube-platform/backend/core/security"
)

const (
	Mask         = "**********"
	Topic        = "settings"
	SealedPrefix = "$sealed$"
	// Maximum CAS retry attempts per section row during Reseal.
	maxResealAttempts = 8
)

var secretType = reflect.TypeFor[Secret]()

// Doc is a section's settings as JSON, e.g. one layer of overrides.
type Doc = map[string]any

// Secret is a string that is masked whenever it is shown.
type Secret string

func (s Secret) MarshalJSON() ([]byte, error) {
	if s == "" {
		return []byte(`""`), nil
	}
	return json.Marshal(Mask)
}

// Section is one typed group of settings. It declares the settings; their
// value is held by the Store the section is registered with, so that two
// stores, e.g. two platforms in one test process, share nothing.
type Section[T any] struct {
	name, title string
	defaults    func() T
	document    Doc
}

// New declares a section. defaults must return a fresh value on every call.
func New[T any](name, title string, defaults func() T) *Section[T] {
	return &Section[T]{name: name, title: title, defaults: defaults, document: jsonSchemaOf[T]()}
}

// Defaults is the section's value before any layer.
func (s *Section[T]) Defaults() T { return s.defaults() }

// Of is the section's value in store: the defaults until the first load. The
// section must be registered with store.
func (s *Section[T]) Of(store *Store) T {
	return store.current(s.name).(T)
}

// Read is the section's value as q sees it in PostgreSQL, where Of is the
// replica's copy, which follows a change a moment late: for what must agree
// with what committed with the change, e.g. a reconciler acting on rows the
// change asked to apply again. Stored overrides that no longer validate
// are left out as a reload leaves them.
func (s *Section[T]) Read(ctx context.Context, store *Store, q db.DBTX) (T, error) {
	doc, err := store.layered(ctx, q, s.name)
	if err != nil {
		var zero T
		return zero, err
	}
	if value, err := s.decode(doc); err == nil {
		return value.(T), nil
	}
	return s.Of(store), nil
}

// Overlay is the section's value in store with the top-level fields of doc
// replaced, validated like any layer: e.g. the settings of one worker.
func (s *Section[T]) Overlay(store *Store, doc Doc) (T, error) {
	gen := store.generation.Load()
	current := s.Of(store)
	if len(doc) == 0 {
		return current, nil
	}
	docRaw, err := json.Marshal(doc)
	if err != nil {
		return current, err
	}
	key := overlayKey{section: s.name, generation: gen, docJSON: string(docRaw)}
	if cached, ok := store.overlays.get(key); ok {
		return cached.(T), nil
	}
	raw, err := json.Marshal(current)
	if err != nil {
		return current, err
	}
	base := Doc{}
	if err := json.Unmarshal(raw, &base); err != nil {
		return current, err
	}
	value, err := s.decode(merge(base, doc))
	if err != nil {
		return current, err
	}
	if store.generation.Load() == gen {
		store.overlays.put(key, value)
	}
	return value.(T), nil
}

// Schema is the JSON schema of the section's value.
func (s *Section[T]) Schema() Doc { return s.document }

func (s *Section[T]) Name() string  { return s.name }
func (s *Section[T]) Title() string { return s.title }

// Validator is a section value with rules its schema cannot state.
type Validator interface {
	Validate() error
}

// Normalizer migrates legacy keys in a raw settings document before unmasking,
// merging, or decoding. It must return a new map rather than mutating its input.
type Normalizer interface {
	NormalizeDoc(Doc) Doc
}

func (s *Section[T]) normalize(doc Doc) Doc {
	if doc == nil {
		return nil
	}
	if n, ok := any(s.defaults()).(Normalizer); ok {
		return n.NormalizeDoc(doc)
	}
	return doc
}

func (s *Section[T]) decode(doc Doc) (any, error) {
	raw, err := json.Marshal(s.normalize(doc))
	if err != nil {
		return nil, err
	}
	value, err := schema.Decode(raw, s.defaults())
	if err != nil {
		return nil, err
	}
	if v, ok := any(value).(Validator); ok {
		if err := v.Validate(); err != nil {
			return nil, apierr.Invalid("%s", err.Error())
		}
	}
	return value, nil
}

func (s *Section[T]) initial() any { return s.defaults() }

func (s *Section[T]) jsonSchema() Doc { return s.document }

func (s *Section[T]) valueType() reflect.Type { return reflect.TypeFor[T]() }

// Entry is a section as the store handles it; only Section implements it.
type Entry interface {
	Name() string
	Title() string
	normalize(Doc) Doc
	decode(Doc) (any, error)
	initial() any
	jsonSchema() Doc
	valueType() reflect.Type
}

// Description is a section as the API shows it, secrets masked.
type Description struct {
	Name   string
	Title  string
	Schema Doc
	Value  Doc
	// Why what is stored or deployed does not validate, while the section
	// keeps its previous value.
	Problem string
	// The top-level fields set through the API, which a reset hands back
	// to the deployment or the default.
	Overridden []string
}

const maxOverlayEntries = 256

type deploymentCache struct {
	valid   bool
	modTime time.Time
	size    int64
	docs    map[string]Doc
}

type overlayKey struct {
	section    string
	generation uint64
	docJSON    string
}

type overlayEntry struct {
	key   overlayKey
	value any
}

type overlayCache struct {
	mu      sync.Mutex
	entries map[overlayKey]*list.Element
	order   *list.List
}

func (c *overlayCache) get(key overlayKey) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return nil, false
	}
	elem, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(elem)
	return elem.Value.(overlayEntry).value, true
}

func (c *overlayCache) put(key overlayKey, value any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[overlayKey]*list.Element)
		c.order = list.New()
	}
	if elem, ok := c.entries[key]; ok {
		c.order.MoveToFront(elem)
		elem.Value = overlayEntry{key: key, value: value}
		return
	}
	if c.order.Len() >= maxOverlayEntries {
		back := c.order.Back()
		c.order.Remove(back)
		delete(c.entries, back.Value.(overlayEntry).key)
	}
	elem := c.order.PushFront(overlayEntry{key: key, value: value})
	c.entries[key] = elem
}

func (c *overlayCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = nil
	c.order = nil
}

// Store owns the registered sections, their layers and their values.
type Store struct {
	pool     *pgxpool.Pool
	file     string
	signer   *security.Signer
	sections []Entry
	byName   map[string]Entry
	// Written at assembly only, so read without a lock.
	values      map[string]*atomic.Value
	hooks       map[string][]Hook
	schemaHooks map[string][]SchemaHook
	onReload    []func(context.Context, []string)
	// One reload at a time, and what the last one found invalid.
	reloading  sync.Mutex
	generation atomic.Uint64
	overlays   overlayCache
	deployMu   sync.RWMutex
	deploy     deploymentCache
	problems   atomic.Pointer[map[string]string]
	// The fields each section's overrides set, as the last reload read them.
	overridden atomic.Pointer[map[string][]string]
	log        *slog.Logger
	// Notifies the other replicas; set by whoever wires the bus.
	Publish func(context.Context)
}

// Hook runs in the transaction that changes a section, with its values
// before and after; an error refuses the change.
type Hook func(ctx context.Context, tx *db.Tx, before, after any) error

// SchemaHook adjusts a copy of a section's JSON Schema before Describe
// returns it, e.g. to supply enum values discovered at assembly.
type SchemaHook func(Doc)

func NewStore(pool *pgxpool.Pool, file string) *Store {
	return &Store{
		pool: pool, file: file, byName: map[string]Entry{}, values: map[string]*atomic.Value{},
		hooks: map[string][]Hook{}, schemaHooks: map[string][]SchemaHook{},
		log:     logging.For("settings"),
		Publish: func(context.Context) {},
	}
}

// SetSigner configures the Signer used to seal settings.Secret fields at rest
// in PostgreSQL and to open them when loading overrides.
func (s *Store) SetSigner(signer *security.Signer) {
	s.signer = signer
}

// Register adds a section; called at assembly only.
func (s *Store) Register(section Entry) error {
	if _, ok := s.byName[section.Name()]; ok {
		return fmt.Errorf("settings section %s is declared twice", section.Name())
	}
	s.sections = append(s.sections, section)
	s.byName[section.Name()] = section
	s.values[section.Name()] = &atomic.Value{}
	s.values[section.Name()].Store(section.initial())
	return nil
}

// Has reports whether a section with the given name is registered.
func (s *Store) Has(name string) bool {
	if s == nil {
		return false
	}
	_, ok := s.byName[name]
	return ok
}

func (s *Store) current(name string) any {
	value, ok := s.values[name]
	if !ok {
		panic(fmt.Sprintf("settings section %s is not registered", name))
	}
	return value.Load()
}

// OnUpdate adds a hook to the changes of a section; called at assembly only.
func (s *Store) OnUpdate(name string, hook Hook) {
	s.hooks[name] = append(s.hooks[name], hook)
}

// OnSchema adds a hook that shapes a section's schema when described; called
// at assembly only.
func (s *Store) OnSchema(name string, hook SchemaHook) {
	s.schemaHooks[name] = append(s.schemaHooks[name], hook)
}

// OnReload registers a callback invoked after Reload applies one or more
// changed sections, receiving the changed section names; called at assembly only.
func (s *Store) OnReload(fn func(context.Context, []string)) {
	s.onReload = append(s.onReload, fn)
}

func (s *Store) deployment() (map[string]Doc, error) {
	if s.file == "" {
		return map[string]Doc{}, nil
	}
	info, err := os.Stat(s.file)
	if errors.Is(err, os.ErrNotExist) {
		s.deployMu.RLock()
		cached := s.deploy.valid
		s.deployMu.RUnlock()
		if cached {
			s.deployMu.Lock()
			s.deploy = deploymentCache{}
			s.deployMu.Unlock()
		}
		return map[string]Doc{}, nil
	}
	if err != nil {
		return nil, err
	}
	modTime, size := info.ModTime(), info.Size()
	s.deployMu.RLock()
	if s.deploy.valid && s.deploy.size == size && s.deploy.modTime.Equal(modTime) {
		docs := s.deploy.docs
		s.deployMu.RUnlock()
		return docs, nil
	}
	s.deployMu.RUnlock()

	s.deployMu.Lock()
	defer s.deployMu.Unlock()
	f, err := os.Open(s.file)
	if errors.Is(err, os.ErrNotExist) {
		s.deploy = deploymentCache{}
		return map[string]Doc{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err = f.Stat()
	if err != nil {
		return nil, err
	}
	modTime, size = info.ModTime(), info.Size()
	if s.deploy.valid && s.deploy.size == size && s.deploy.modTime.Equal(modTime) {
		return s.deploy.docs, nil
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	docs := map[string]Doc{}
	if err := yaml.Unmarshal(raw, &docs); err != nil {
		return nil, fmt.Errorf("settings file %s: %w", s.file, err)
	}
	s.deploy = deploymentCache{valid: true, modTime: modTime, size: size, docs: docs}
	return docs, nil
}

// layered is a section's deployed settings with its overrides as q reads them.
func (s *Store) layered(ctx context.Context, q db.DBTX, name string) (Doc, error) {
	deployed, err := s.deployment()
	if err != nil {
		return nil, err
	}
	stored := Doc{}
	err = q.QueryRow(ctx, "SELECT value FROM settings WHERE name = $1", name).Scan(&stored)
	if err != nil && !db.IsNotFound(err) {
		return nil, err
	}
	if section, ok := s.byName[name]; ok {
		stored, err = s.openDoc(section, stored)
		if err != nil {
			return nil, err
		}
	}
	return merge(deployed[name], stored), nil
}

// merge layers docs, the later ones winning field by field at the top level only.
func merge(docs ...Doc) Doc {
	merged := Doc{}
	for _, doc := range docs {
		maps.Copy(merged, doc)
	}
	return merged
}

// Reload reads every layer and replaces the sections that validate. A
// section that does not keeps its previous value and has its problem
// reported in Describe; only a layer that cannot be read is an error.
// Reloads run one at a time, so that a reload that read before a change
// cannot store its values after one that read since.
func (s *Store) Reload(ctx context.Context) error {
	changed, err := s.reload(ctx)
	if err != nil {
		return err
	}
	if len(changed) > 0 {
		for _, fn := range s.onReload {
			fn(ctx, changed)
		}
	}
	return nil
}

func (s *Store) reload(ctx context.Context) ([]string, error) {
	s.reloading.Lock()
	defer s.reloading.Unlock()
	deployed, err := s.deployment()
	if err != nil {
		return nil, err
	}
	overrides := map[string]Doc{}
	rows, err := s.pool.Query(ctx, "SELECT name, value FROM settings")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var value Doc
		if err := rows.Scan(&name, &value); err != nil {
			return nil, err
		}
		overrides[name] = value
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return s.apply(deployed, overrides), nil
}

func (s *Store) apply(deployed, overrides map[string]Doc) []string {
	problems := map[string]string{}
	var changed []string
	for _, section := range s.sections {
		name := section.Name()
		stored, err := s.openDoc(section, overrides[name])
		if err != nil {
			problems[name] = err.Error()
			continue
		}
		value, err := section.decode(merge(deployed[name], stored))
		if err != nil {
			problems[name] = err.Error()
			continue
		}
		if !reflect.DeepEqual(s.values[name].Load(), value) {
			s.values[name].Store(value)
			changed = append(changed, name)
		}
	}
	for name, problem := range problems {
		if s.problems.Load() == nil || (*s.problems.Load())[name] != problem {
			s.log.Error("a settings section keeps its previous value", "section", name, "problem", problem)
		}
	}
	s.problems.Store(&problems)
	overridden := map[string][]string{}
	for name, doc := range overrides {
		overridden[name] = slices.Sorted(maps.Keys(doc))
	}
	s.overridden.Store(&overridden)
	if len(changed) > 0 {
		s.generation.Add(1)
		s.overlays.clear()
	}
	return changed
}

func (s *Store) describe(section Entry, value any) Description {
	raw, _ := json.Marshal(value)
	doc := Doc{}
	_ = json.Unmarshal(raw, &doc)
	schemaDoc := section.jsonSchema()
	if hooks := s.schemaHooks[section.Name()]; len(hooks) > 0 {
		schemaDoc = cloneDoc(schemaDoc)
		for _, hook := range hooks {
			hook(schemaDoc)
		}
	}
	return Description{Name: section.Name(), Title: section.Title(), Schema: schemaDoc, Value: doc}
}

func (s *Store) Describe() []Description {
	out := make([]Description, 0, len(s.sections))
	var problems map[string]string
	if p := s.problems.Load(); p != nil {
		problems = *p
	}
	var overridden map[string][]string
	if o := s.overridden.Load(); o != nil {
		overridden = *o
	}
	for _, section := range s.sections {
		d := s.describe(section, s.current(section.Name()))
		d.Problem = problems[section.Name()]
		d.Overridden = overridden[section.Name()]
		out = append(out, d)
	}
	return out
}

// Update merges patch into the stored overrides of a section. A null field
// drops its override, handing it back to the deployment. Masked secrets in
// patch keep their stored value.
func (s *Store) Update(ctx context.Context, tx *db.Tx, name string, patch Doc) (Description, error) {
	section, ok := s.byName[name]
	if !ok {
		return Description{}, apierr.NotFound("not_found", "unknown settings section '%s'", name)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO settings (name) VALUES ($1) ON CONFLICT DO NOTHING", name); err != nil {
		return Description{}, err
	}
	stored := Doc{}
	if err := tx.QueryRow(ctx, "SELECT value FROM settings WHERE name = $1 FOR UPDATE", name).Scan(&stored); err != nil {
		return Description{}, err
	}
	stored, err := s.openDoc(section, stored)
	if err != nil {
		return Description{}, err
	}
	deployed, err := s.deployment()
	if err != nil {
		return Description{}, err
	}
	schema := section.jsonSchema()
	dep := deployed[name]
	if hasLegacyKeys(dep, schema) {
		dep = section.normalize(dep)
	}
	base := stored
	if hasLegacyKeys(stored, schema) {
		base = section.normalize(stored)
	}
	current := merge(dep, base)
	incoming := patch
	if hasLegacyKeys(patch, schema) {
		incoming = section.normalize(patch)
	}
	var lost []string
	unmasked := unmask(incoming, current, name, &lost).(Doc)
	if len(lost) > 0 {
		return Description{}, apierr.New(http.StatusUnprocessableEntity, "secret_unknown",
			"%s: masked, but no secret is kept for it: give it again", strings.Join(lost, ", "))
	}
	merged := merge(base, unmasked)
	for key, value := range merged {
		if value == nil {
			delete(merged, key)
		}
	}
	nextEffective := merge(dep, merged)
	defaultsDoc := defaultDocOf(section)
	var originLost []string
	checkSecretOrigins(
		section.valueType(), name,
		incoming,
		merge(defaultsDoc, current),
		merge(defaultsDoc, nextEffective),
		merge(defaultsDoc, dep),
		&originLost,
	)
	if len(originLost) > 0 {
		slices.Sort(originLost)
		return Description{}, apierr.New(http.StatusUnprocessableEntity, "secret_unknown",
			"%s: target endpoint changed; enter the secret again", strings.Join(originLost, ", "))
	}
	value, err := section.decode(nextEffective)
	if err != nil {
		return Description{}, err
	}
	if hooks := s.hooks[name]; len(hooks) > 0 {
		before, err := section.decode(current)
		if err != nil {
			// What is stored no longer validates, e.g. after an upgrade.
			before = s.current(name)
		}
		for _, hook := range hooks {
			if err := hook(ctx, tx, before, value); err != nil {
				return Description{}, err
			}
		}
	}
	toStore := s.sealDoc(section, merged)
	if _, err := tx.Exec(ctx, "UPDATE settings SET value = $2 WHERE name = $1", name, toStore); err != nil {
		return Description{}, err
	}
	tx.OnCommit(s.Publish)
	// Read-your-writes for this replica; the others follow through the bus.
	tx.OnCommit(func(ctx context.Context) { _ = s.Reload(ctx) })
	described := s.describe(section, value)
	described.Overridden = slices.Sorted(maps.Keys(merged))
	return described, nil
}

// Reseal re-encrypts any legacy plaintext or stale-key settings.Secret values
// in the settings table under the current Signer key using compare-and-swap on
// the row's JSONB value so concurrent settings updates are never overwritten.
func (s *Store) Reseal(ctx context.Context, tx *db.Tx) (int, error) {
	if s.signer == nil {
		return 0, nil
	}
	type row struct {
		name string
		raw  []byte
	}
	rows, err := tx.Query(ctx, "SELECT name, value FROM settings ORDER BY name")
	if err != nil {
		return 0, err
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.name, &r.raw); err != nil {
			rows.Close()
			return 0, err
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	updated := 0
	for _, r := range all {
		section, ok := s.byName[r.name]
		if !ok {
			continue
		}
		curRaw := r.raw
		done := false
		for range maxResealAttempts {
			doc := Doc{}
			if len(curRaw) > 0 {
				if err := json.Unmarshal(curRaw, &doc); err != nil {
					return updated, fmt.Errorf("settings %s: %w", r.name, err)
				}
			}
			nextDoc, changed, err := s.resealDoc(section, doc)
			if err != nil {
				return updated, fmt.Errorf("settings %s: %w", r.name, err)
			}
			if !changed {
				done = true
				break
			}
			tag, err := tx.Exec(ctx,
				"UPDATE settings SET value = $2 WHERE name = $1 AND value = $3::jsonb",
				r.name, nextDoc, curRaw)
			if err != nil {
				return updated, err
			}
			if tag.RowsAffected() == 1 {
				updated++
				done = true
				break
			}
			// Concurrent writer updated or deleted this section; reload and only
			// reseal if secrets remain stale or unsealed.
			var fresh []byte
			err = tx.QueryRow(ctx, "SELECT value FROM settings WHERE name = $1", r.name).Scan(&fresh)
			if db.IsNotFound(err) {
				done = true
				break
			}
			if err != nil {
				return updated, err
			}
			curRaw = fresh
		}
		if !done {
			return updated, fmt.Errorf("settings %s changed concurrently during reseal", r.name)
		}
	}
	return updated, nil
}

// unmask replaces masked secrets in an incoming document with the stored
// ones. List elements are matched by their "name". A mask with no stored
// secret behind it, e.g. of an element renamed or of a list read before
// another replaced it, is added to lost: taking it for empty would drop
// the secret without anyone knowing.
func unmask(incoming, stored any, path string, lost *[]string) any {
	switch value := incoming.(type) {
	case string:
		if value != Mask {
			return value
		}
		if kept, ok := stored.(string); ok && kept != "" {
			return kept
		}
		*lost = append(*lost, path)
	case Doc:
		old, _ := stored.(Doc)
		out := Doc{}
		for key, item := range value {
			out[key] = unmask(item, old[key], path+"."+key, lost)
		}
		return out
	case []any:
		old, _ := stored.([]any)
		byName := map[string]any{}
		for _, item := range old {
			if name, ok := nameOf(item); ok {
				byName[name] = item
			}
		}
		out := make([]any, len(value))
		for i, item := range value {
			var match any
			at := fmt.Sprintf("%s[%d]", path, i)
			if name, ok := nameOf(item); ok {
				match, at = byName[name], fmt.Sprintf("%s[%s]", path, name)
			}
			out[i] = unmask(item, match, at, lost)
		}
		return out
	}
	return incoming
}

func nameOf(item any) (string, bool) {
	doc, ok := item.(Doc)
	if !ok {
		return "", false
	}
	name, ok := doc["name"].(string)
	return name, ok
}

// hasLegacyKeys reports whether doc carries a top-level key that is absent from
// schema's properties, e.g. a renamed field from an earlier release.
func hasLegacyKeys(doc, schema Doc) bool {
	if len(doc) == 0 {
		return false
	}
	props, _ := schema["properties"].(Doc)
	for key := range doc {
		if _, ok := props[key]; !ok {
			return true
		}
	}
	return false
}

func defaultDocOf(section Entry) Doc {
	raw, err := json.Marshal(section.initial())
	if err != nil {
		return Doc{}
	}
	doc := Doc{}
	_ = json.Unmarshal(raw, &doc)
	return doc
}

func derefType(t reflect.Type) reflect.Type {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func structFieldsByJSON(t reflect.Type) map[string]reflect.StructField {
	fields := map[string]reflect.StructField{}
	for _, f := range reflect.VisibleFields(t) {
		if f.Anonymous && f.Tag.Get("json") == "" {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name == "" {
			name = f.Name
		}
		fields[name] = f
	}
	return fields
}

func (s *Store) openDoc(section Entry, doc Doc) (Doc, error) {
	if len(doc) == 0 {
		return doc, nil
	}
	work := doc
	if hasLegacyKeys(doc, section.jsonSchema()) {
		work = section.normalize(doc)
	}
	out, err := openSecretsValue(s.signer, work, section.valueType())
	if err != nil {
		return nil, err
	}
	return out.(Doc), nil
}

func openSecretsValue(signer *security.Signer, val any, t reflect.Type) (any, error) {
	t = derefType(t)
	if val == nil || t == nil {
		return val, nil
	}
	if t == secretType {
		str, ok := val.(string)
		if !ok {
			return val, nil
		}
		return openSecret(signer, str)
	}
	switch t.Kind() {
	case reflect.Struct:
		doc, ok := val.(Doc)
		if !ok {
			return val, nil
		}
		fields := structFieldsByJSON(t)
		out := make(Doc, len(doc))
		for k, v := range doc {
			if f, ok := fields[k]; ok {
				opened, err := openSecretsValue(signer, v, f.Type)
				if err != nil {
					return nil, err
				}
				out[k] = opened
			} else {
				out[k] = v
			}
		}
		return out, nil
	case reflect.Slice, reflect.Array:
		items, ok := val.([]any)
		if !ok {
			return val, nil
		}
		out := make([]any, len(items))
		for i, item := range items {
			opened, err := openSecretsValue(signer, item, t.Elem())
			if err != nil {
				return nil, err
			}
			out[i] = opened
		}
		return out, nil
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return val, nil
		}
		doc, ok := val.(Doc)
		if !ok {
			return val, nil
		}
		out := make(Doc, len(doc))
		for k, v := range doc {
			opened, err := openSecretsValue(signer, v, t.Elem())
			if err != nil {
				return nil, err
			}
			out[k] = opened
		}
		return out, nil
	}
	return val, nil
}

func openSecret(signer *security.Signer, val string) (string, error) {
	if !strings.HasPrefix(val, SealedPrefix) {
		// Legacy plaintext value stored prior to encryption rollout.
		return val, nil
	}
	if signer == nil {
		return "", errors.New("sealed settings secret cannot be opened without a signer")
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(val, SealedPrefix))
	if err != nil {
		return "", fmt.Errorf("malformed sealed settings secret: %w", err)
	}
	plain, err := signer.Open(raw)
	if err != nil {
		return "", fmt.Errorf("opening sealed settings secret: %w", err)
	}
	return string(plain), nil
}

func (s *Store) sealDoc(section Entry, doc Doc) Doc {
	if len(doc) == 0 || s.signer == nil {
		return doc
	}
	return sealSecretsValue(s.signer, doc, section.valueType()).(Doc)
}

func sealSecretsValue(signer *security.Signer, val any, t reflect.Type) any {
	t = derefType(t)
	if val == nil || t == nil {
		return val
	}
	if t == secretType {
		str, ok := val.(string)
		if !ok || str == "" {
			return val
		}
		return SealedPrefix + base64.RawStdEncoding.EncodeToString(signer.Seal([]byte(str)))
	}
	switch t.Kind() {
	case reflect.Struct:
		doc, ok := val.(Doc)
		if !ok {
			return val
		}
		fields := structFieldsByJSON(t)
		out := make(Doc, len(doc))
		for k, v := range doc {
			if f, ok := fields[k]; ok {
				out[k] = sealSecretsValue(signer, v, f.Type)
			} else {
				out[k] = v
			}
		}
		return out
	case reflect.Slice, reflect.Array:
		items, ok := val.([]any)
		if !ok {
			return val
		}
		out := make([]any, len(items))
		for i, item := range items {
			out[i] = sealSecretsValue(signer, item, t.Elem())
		}
		return out
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return val
		}
		doc, ok := val.(Doc)
		if !ok {
			return val
		}
		out := make(Doc, len(doc))
		for k, v := range doc {
			out[k] = sealSecretsValue(signer, v, t.Elem())
		}
		return out
	}
	return val
}

func (s *Store) resealDoc(section Entry, doc Doc) (Doc, bool, error) {
	if len(doc) == 0 || s.signer == nil {
		return doc, false, nil
	}
	work := doc
	if hasLegacyKeys(doc, section.jsonSchema()) {
		work = section.normalize(doc)
	}
	out, changed, err := resealSecretsValue(s.signer, work, section.valueType())
	if err != nil {
		return nil, false, err
	}
	if !changed {
		return doc, false, nil
	}
	return out.(Doc), true, nil
}

func resealSecretsValue(signer *security.Signer, val any, t reflect.Type) (any, bool, error) {
	t = derefType(t)
	if val == nil || t == nil {
		return val, false, nil
	}
	if t == secretType {
		str, ok := val.(string)
		if !ok || str == "" {
			return val, false, nil
		}
		if !strings.HasPrefix(str, SealedPrefix) {
			return SealedPrefix + base64.RawStdEncoding.EncodeToString(signer.Seal([]byte(str))), true, nil
		}
		raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(str, SealedPrefix))
		if err != nil {
			return nil, false, fmt.Errorf("malformed sealed settings secret: %w", err)
		}
		next, changed, err := signer.Reseal(raw)
		if err != nil {
			return nil, false, err
		}
		if !changed {
			return str, false, nil
		}
		return SealedPrefix + base64.RawStdEncoding.EncodeToString(next), true, nil
	}
	switch t.Kind() {
	case reflect.Struct:
		doc, ok := val.(Doc)
		if !ok {
			return val, false, nil
		}
		fields := structFieldsByJSON(t)
		out := make(Doc, len(doc))
		anyChanged := false
		for k, v := range doc {
			if f, ok := fields[k]; ok {
				next, changed, err := resealSecretsValue(signer, v, f.Type)
				if err != nil {
					return nil, false, err
				}
				out[k] = next
				anyChanged = anyChanged || changed
			} else {
				out[k] = v
			}
		}
		return out, anyChanged, nil
	case reflect.Slice, reflect.Array:
		items, ok := val.([]any)
		if !ok {
			return val, false, nil
		}
		out := make([]any, len(items))
		anyChanged := false
		for i, item := range items {
			next, changed, err := resealSecretsValue(signer, item, t.Elem())
			if err != nil {
				return nil, false, err
			}
			out[i] = next
			anyChanged = anyChanged || changed
		}
		return out, anyChanged, nil
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return val, false, nil
		}
		doc, ok := val.(Doc)
		if !ok {
			return val, false, nil
		}
		out := make(Doc, len(doc))
		anyChanged := false
		for k, v := range doc {
			next, changed, err := resealSecretsValue(signer, v, t.Elem())
			if err != nil {
				return nil, false, err
			}
			out[k] = next
			anyChanged = anyChanged || changed
		}
		return out, anyChanged, nil
	}
	return val, false, nil
}

func isPrimaryOriginField(name string, f reflect.StructField) bool {
	if f.Tag.Get("origin") == "true" {
		return true
	}
	switch name {
	case "endpoint", "url", "host", "issuer", "address":
		return true
	}
	for _, suffix := range []string{"_endpoint", "_url", "_host", "_issuer", "_address"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

func isTransportModifierField(name string) bool {
	switch name {
	case "port", "security":
		return true
	}
	return strings.HasSuffix(name, "_port") || strings.HasSuffix(name, "_security")
}

func stringVal(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func originValuesEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	as, aok := a.(string)
	bs, bok := b.(string)
	if aok || bok {
		return strings.TrimSpace(as) == strings.TrimSpace(bs)
	}
	ar, _ := json.Marshal(a)
	br, _ := json.Marshal(b)
	return string(ar) == string(br)
}

// checkSecretOrigins rejects preserving an existing secret (whether via Mask,
// omission in a partial patch, or nil reset to a different origin) whenever a
// sibling target endpoint/host/URL/port/TLS-security field changes to an active
// destination, preventing exfiltration of stored or deployment-level secrets.
func checkSecretOrigins(t reflect.Type, path string, incoming, oldEff, newEff, depEff any, violations *[]string) {
	t = derefType(t)
	if t == nil || incoming == nil {
		return
	}
	switch t.Kind() {
	case reflect.Struct:
		incDoc, ok := incoming.(Doc)
		if !ok {
			return
		}
		oldDoc, _ := oldEff.(Doc)
		newDoc, _ := newEff.(Doc)
		depDoc, _ := depEff.(Doc)
		fields := structFieldsByJSON(t)

		var primaryOrigins, transportMods, secrets []string
		for name, f := range fields {
			if isPrimaryOriginField(name, f) {
				primaryOrigins = append(primaryOrigins, name)
			} else if isTransportModifierField(name) {
				transportMods = append(transportMods, name)
			}
			if derefType(f.Type) == secretType {
				secrets = append(secrets, name)
			}
		}

		if len(secrets) > 0 && len(primaryOrigins) > 0 {
			hasActivePrimary := false
			for _, k := range primaryOrigins {
				if stringVal(newDoc[k]) != "" {
					hasActivePrimary = true
					break
				}
			}
			if hasActivePrimary {
				originChanged := false
				for _, k := range primaryOrigins {
					if !originValuesEqual(oldDoc[k], newDoc[k]) {
						originChanged = true
						break
					}
				}
				if !originChanged {
					for _, k := range transportMods {
						if !originValuesEqual(oldDoc[k], newDoc[k]) {
							originChanged = true
							break
						}
					}
				}
				matchesDepOrigin := true
				for _, k := range slices.Concat(primaryOrigins, transportMods) {
					if !originValuesEqual(depDoc[k], newDoc[k]) {
						matchesDepOrigin = false
						break
					}
				}
				for _, k := range secrets {
					if stringVal(newDoc[k]) == "" {
						continue
					}
					incVal, present := incDoc[k]
					switch {
					case present && incVal == nil:
						// Resetting to a deployment secret is only safe when the effective
						// origin and transport settings match deployment, even if the
						// origin was changed in an earlier request.
						if !matchesDepOrigin {
							*violations = append(*violations, path+"."+k)
						}
					case originChanged && !present:
						// Partial patch omitted the secret while repointing the endpoint.
						*violations = append(*violations, path+"."+k)
					case originChanged && incVal == Mask:
						*violations = append(*violations, path+"."+k)
					}
				}
			}
		}

		for name, incVal := range incDoc {
			f, ok := fields[name]
			if !ok || incVal == nil {
				continue
			}
			ft := derefType(f.Type)
			if ft == secretType {
				continue
			}
			checkSecretOrigins(ft, path+"."+name, incVal, oldDoc[name], newDoc[name], depDoc[name], violations)
		}

	case reflect.Slice, reflect.Array:
		incItems, ok := incoming.([]any)
		if !ok {
			return
		}
		oldItems, _ := oldEff.([]any)
		newItems, _ := newEff.([]any)
		depItems, _ := depEff.([]any)

		oldByName := map[string]any{}
		for _, item := range oldItems {
			if name, ok := nameOf(item); ok {
				oldByName[name] = item
			}
		}
		depByName := map[string]any{}
		for _, item := range depItems {
			if name, ok := nameOf(item); ok {
				depByName[name] = item
			}
		}

		for i, incItem := range incItems {
			var oldMatch, depMatch, newMatch any
			at := fmt.Sprintf("%s[%d]", path, i)
			if i < len(newItems) {
				newMatch = newItems[i]
			}
			if name, ok := nameOf(incItem); ok {
				oldMatch, depMatch, at = oldByName[name], depByName[name], fmt.Sprintf("%s[%s]", path, name)
			} else if i < len(oldItems) {
				oldMatch = oldItems[i]
				if i < len(depItems) {
					depMatch = depItems[i]
				}
			}
			if oldMatch == nil {
				// Brand-new element: no prior secret to preserve.
				continue
			}
			checkSecretOrigins(t.Elem(), at, incItem, oldMatch, newMatch, depMatch, violations)
		}
	}
}
