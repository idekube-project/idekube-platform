// Package settings holds runtime settings: typed sections, layered and hot-reloaded.
//
// A module declares a Section. Its effective value is, from weakest to
// strongest: the defaults in code, the deployment's settings file, and the
// overrides operators make through the API, which are stored in PostgreSQL.
// Each replica keeps a validated in-memory copy that is refreshed when another
// replica publishes a change, and periodically in case the message was lost.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgxpool"
	"sigs.k8s.io/yaml"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/schema"
)

const (
	Mask  = "**********"
	Topic = "settings"
)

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

// Section is one typed group of settings. Get is safe to call at any time and
// returns the defaults until the first load.
type Section[T any] struct {
	name, title string
	defaults    func() T
	current     atomic.Pointer[T]
	document    Doc
}

// New declares a section. defaults must return a fresh value on every call.
func New[T any](name, title string, defaults func() T) *Section[T] {
	s := &Section[T]{name: name, title: title, defaults: defaults, document: jsonSchemaOf[T]()}
	value := defaults()
	s.current.Store(&value)
	return s
}

func (s *Section[T]) Get() T {
	return *s.current.Load()
}

// Set replaces the value on this replica only; meant for tests.
func (s *Section[T]) Set(value T) {
	s.current.Store(&value)
}

// Overlay is the section's current value with the top-level fields of doc
// replaced, validated like any layer: e.g. the settings of one worker.
func (s *Section[T]) Overlay(doc Doc) (T, error) {
	if len(doc) == 0 {
		return s.Get(), nil
	}
	raw, err := json.Marshal(s.Get())
	if err != nil {
		return s.Get(), err
	}
	base := Doc{}
	if err := json.Unmarshal(raw, &base); err != nil {
		return s.Get(), err
	}
	value, err := s.decode(merge(base, doc))
	if err != nil {
		return s.Get(), err
	}
	return *value, nil
}

// Schema is the JSON schema of the section's value.
func (s *Section[T]) Schema() Doc { return s.document }

func (s *Section[T]) Name() string  { return s.name }
func (s *Section[T]) Title() string { return s.title }

// Validator is a section value with rules its schema cannot state.
type Validator interface {
	Validate() error
}

func (s *Section[T]) decode(doc Doc) (*T, error) {
	raw, err := json.Marshal(doc)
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
	return &value, nil
}

func (s *Section[T]) load(doc Doc) error {
	value, err := s.decode(doc)
	if err != nil {
		return err
	}
	s.current.Store(value)
	return nil
}

func (s *Section[T]) check(doc Doc) (any, error) {
	value, err := s.decode(doc)
	if err != nil {
		return nil, err
	}
	return *value, nil
}

func (s *Section[T]) value() any { return s.Get() }

func (s *Section[T]) jsonSchema() Doc { return s.document }

// Entry is a section as the store handles it; only Section implements it.
type Entry interface {
	Name() string
	Title() string
	load(Doc) error
	check(Doc) (any, error)
	value() any
	jsonSchema() Doc
}

// Description is a section as the API shows it, secrets masked.
type Description struct {
	Name   string
	Title  string
	Schema Doc
	Value  Doc
}

// Store owns the registered sections and their layers.
type Store struct {
	pool     *pgxpool.Pool
	file     string
	sections []Entry
	byName   map[string]Entry
	hooks    map[string][]Hook
	// Notifies the other replicas; set by whoever wires the bus.
	Publish func(context.Context)
}

// Hook runs in the transaction that changes a section, with its values
// before and after; an error refuses the change.
type Hook func(ctx context.Context, tx *db.Tx, before, after any) error

func NewStore(pool *pgxpool.Pool, file string) *Store {
	return &Store{
		pool: pool, file: file, byName: map[string]Entry{}, hooks: map[string][]Hook{},
		Publish: func(context.Context) {},
	}
}

// Register adds a section; called at assembly only.
func (s *Store) Register(section Entry) error {
	if _, ok := s.byName[section.Name()]; ok {
		return fmt.Errorf("settings section %s is declared twice", section.Name())
	}
	s.sections = append(s.sections, section)
	s.byName[section.Name()] = section
	return nil
}

// OnUpdate adds a hook to the changes of a section; called at assembly only.
func (s *Store) OnUpdate(name string, hook Hook) {
	s.hooks[name] = append(s.hooks[name], hook)
}

func (s *Store) deployment() (map[string]Doc, error) {
	docs := map[string]Doc{}
	if s.file == "" {
		return docs, nil
	}
	raw, err := os.ReadFile(s.file)
	if errors.Is(err, os.ErrNotExist) {
		return docs, nil
	}
	if err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(raw, &docs); err != nil {
		return nil, fmt.Errorf("settings file %s: %w", s.file, err)
	}
	return docs, nil
}

// merge layers docs, the later ones winning field by field at the top level only.
func merge(docs ...Doc) Doc {
	merged := Doc{}
	for _, doc := range docs {
		maps.Copy(merged, doc)
	}
	return merged
}

// Reload reads every layer and replaces the sections that validate; a section
// that does not keeps its previous value and is reported.
func (s *Store) Reload(ctx context.Context) error {
	deployed, err := s.deployment()
	if err != nil {
		return err
	}
	overrides := map[string]Doc{}
	rows, err := s.pool.Query(ctx, "SELECT name, value FROM settings")
	if err != nil {
		return err
	}
	for rows.Next() {
		var name string
		var value Doc
		if err := rows.Scan(&name, &value); err != nil {
			return err
		}
		overrides[name] = value
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var errs []error
	for _, section := range s.sections {
		if err := section.load(merge(deployed[section.Name()], overrides[section.Name()])); err != nil {
			errs = append(errs, fmt.Errorf("settings section %s: %w", section.Name(), err))
		}
	}
	return errors.Join(errs...)
}

func describe(section Entry, value any) Description {
	raw, _ := json.Marshal(value)
	doc := Doc{}
	_ = json.Unmarshal(raw, &doc)
	return Description{Name: section.Name(), Title: section.Title(), Schema: section.jsonSchema(), Value: doc}
}

func (s *Store) Describe() []Description {
	out := make([]Description, 0, len(s.sections))
	for _, section := range s.sections {
		out = append(out, describe(section, section.value()))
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
	deployed, err := s.deployment()
	if err != nil {
		return Description{}, err
	}
	current := merge(deployed[name], stored)
	merged := merge(stored, unmask(patch, current).(Doc))
	for key, value := range merged {
		if value == nil {
			delete(merged, key)
		}
	}
	value, err := section.check(merge(deployed[name], merged))
	if err != nil {
		return Description{}, err
	}
	if hooks := s.hooks[name]; len(hooks) > 0 {
		before, err := section.check(current)
		if err != nil {
			// What is stored no longer validates, e.g. after an upgrade.
			before = section.value()
		}
		for _, hook := range hooks {
			if err := hook(ctx, tx, before, value); err != nil {
				return Description{}, err
			}
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE settings SET value = $2 WHERE name = $1", name, merged); err != nil {
		return Description{}, err
	}
	tx.OnCommit(s.Publish)
	// Read-your-writes for this replica; the others follow through the bus.
	tx.OnCommit(func(ctx context.Context) { _ = s.Reload(ctx) })
	return describe(section, value), nil
}

// unmask replaces masked secrets in an incoming document with the stored
// ones. List elements are matched by their "name".
func unmask(incoming, stored any) any {
	switch value := incoming.(type) {
	case string:
		if value == Mask {
			return stored
		}
	case Doc:
		old, _ := stored.(Doc)
		out := Doc{}
		for key, item := range value {
			out[key] = unmask(item, old[key])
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
			if name, ok := nameOf(item); ok {
				match = byName[name]
			}
			out[i] = unmask(item, match)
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
