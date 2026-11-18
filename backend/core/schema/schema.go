// Package schema checks values against the JSON Schema of their Go type, for
// input that does not arrive through a typed API body: settings layers and
// template specs, which are stored as written.
package schema

import (
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"strings"
	"sync"

	"github.com/danielgtaylor/huma/v2"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
)

type compiled struct {
	registry huma.Registry
	root     *huma.Schema
}

var cache sync.Map

func of(t reflect.Type) compiled {
	if c, ok := cache.Load(t); ok {
		return c.(compiled)
	}
	registry := huma.NewMapRegistry("#/$defs/", huma.DefaultSchemaNamer)
	c := compiled{registry: registry, root: registry.Schema(t, false, t.Name())}
	cache.Store(t, c)
	return c
}

// Of is the schema of T and the registry its references resolve in.
func Of[T any]() (*huma.Schema, huma.Registry) {
	c := of(reflect.TypeFor[T]())
	return c.root, c.registry
}

// Violation is one way a value breaks its schema. Path names the properties
// and indices leading to it; empty for the value itself.
type Violation struct {
	Path    []string
	Message string
}

var segment = regexp.MustCompile(`([^.\[\]]+)|\[(\d+)\]`)

// Validate checks a decoded JSON document (maps, slices, float64, ...)
// against the schema of T and reports every violation.
func Validate[T any](document any) []Violation {
	c := of(reflect.TypeFor[T]())
	result := &huma.ValidateResult{}
	huma.Validate(c.registry, c.root, huma.NewPathBuffer([]byte{}, 0), huma.ModeWriteToServer, document, result)
	out := make([]Violation, 0, len(result.Errors))
	for _, err := range result.Errors {
		detail, ok := errors.AsType[*huma.ErrorDetail](err)
		if !ok {
			out = append(out, Violation{Message: err.Error()})
			continue
		}
		v := Violation{Message: detail.Message}
		for _, match := range segment.FindAllStringSubmatch(detail.Location, -1) {
			v.Path = append(v.Path, match[1]+match[2])
		}
		out = append(out, v)
	}
	return out
}

// Check validates value against the tags of its type (minimum, pattern,
// enum, ...) and reports the first violation as an invalid input.
func Check[T any](value T) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return err
	}
	c := of(reflect.TypeFor[T]())
	result := &huma.ValidateResult{}
	huma.Validate(c.registry, c.root, huma.NewPathBuffer([]byte{}, 0), huma.ModeWriteToServer, generic, result)
	if len(result.Errors) == 0 {
		return nil
	}
	if detail, ok := errors.AsType[*huma.ErrorDetail](result.Errors[0]); ok {
		return apierr.Invalid("%s: %s", strings.TrimPrefix(detail.Location, "."), detail.Message)
	}
	return apierr.Invalid("%v", result.Errors[0])
}

// Decode reads raw into a value that starts from defaults, then checks it.
// Fields raw does not know are ignored.
func Decode[T any](raw []byte, defaults T) (T, error) {
	value := defaults
	if err := json.Unmarshal(raw, &value); err != nil {
		if typeErr, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
			return value, apierr.Invalid("%s: expected %s", typeErr.Field, typeErr.Type)
		}
		return value, apierr.Invalid("%v", err)
	}
	return value, Check(value)
}
