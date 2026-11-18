package api

import (
	"encoding/json"
	"reflect"

	"github.com/danielgtaylor/huma/v2"
)

// Nullable is a value that may be null. In an input it also tells an absent
// field (Set false) from an explicit null, which PATCH semantics need.
type Nullable[T any] struct {
	Value T
	Valid bool
	Set   bool
}

func Some[T any](value T) Nullable[T] {
	return Nullable[T]{Value: value, Valid: true, Set: true}
}

// Of is Some for a non-nil pointer and null otherwise.
func Of[T any](value *T) Nullable[T] {
	if value == nil {
		return Nullable[T]{Set: true}
	}
	return Some(*value)
}

// Ptr is the value, or nil when null.
func (n Nullable[T]) Ptr() *T {
	if !n.Valid {
		return nil
	}
	return &n.Value
}

func (n Nullable[T]) MarshalJSON() ([]byte, error) {
	if !n.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(n.Value)
}

func (n *Nullable[T]) UnmarshalJSON(data []byte) error {
	n.Set = true
	if string(data) == "null" {
		n.Valid = false
		return nil
	}
	n.Valid = true
	return json.Unmarshal(data, &n.Value)
}

func (n Nullable[T]) Schema(r huma.Registry) *huma.Schema {
	inner := r.Schema(reflect.TypeFor[T](), true, "")
	if inner.Ref == "" {
		nullable := *inner
		nullable.Nullable = true
		return &nullable
	}
	return &huma.Schema{AnyOf: []*huma.Schema{inner, {Type: "null"}}}
}
