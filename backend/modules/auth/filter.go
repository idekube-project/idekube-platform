package auth

import (
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// matches reports whether doc satisfies a MongoDB-style query: dotted field
// paths that reach into arrays, $and/$or/$nor, and the comparison operators
// $eq $ne $gt $gte $lt $lte $in $nin $exists $regex (with $options) and $not.
func matches(query map[string]any, doc any) bool {
	for key, condition := range query {
		var ok bool
		switch key {
		case "$and":
			ok = all(condition, func(q map[string]any) bool { return matches(q, doc) })
		case "$or":
			ok = some(condition, func(q map[string]any) bool { return matches(q, doc) })
		case "$nor":
			ok = !some(condition, func(q map[string]any) bool { return matches(q, doc) })
		default:
			ok = satisfies(resolve(doc, strings.Split(key, ".")), condition)
		}
		if !ok {
			return false
		}
	}
	return true
}

func queries(value any) []map[string]any {
	list, _ := value.([]any)
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if q, ok := item.(map[string]any); ok {
			out = append(out, q)
		}
	}
	return out
}

func all(value any, f func(map[string]any) bool) bool {
	for _, q := range queries(value) {
		if !f(q) {
			return false
		}
	}
	return true
}

func some(value any, f func(map[string]any) bool) bool {
	return slices.ContainsFunc(queries(value), f)
}

// resolve returns every value at path; an array on the way fans out to its elements.
func resolve(doc any, path []string) []any {
	if len(path) == 0 {
		return []any{doc}
	}
	switch value := doc.(type) {
	case map[string]any:
		child, ok := value[path[0]]
		if !ok {
			return nil
		}
		return resolve(child, path[1:])
	case []any:
		var out []any
		for _, item := range value {
			out = append(out, resolve(item, path)...)
		}
		return out
	}
	return nil
}

func isOperators(condition any) (map[string]any, bool) {
	ops, ok := condition.(map[string]any)
	if !ok || len(ops) == 0 {
		return nil, false
	}
	for key := range ops {
		if !strings.HasPrefix(key, "$") {
			return nil, false
		}
	}
	return ops, true
}

func satisfies(values []any, condition any) bool {
	ops, ok := isOperators(condition)
	if !ok {
		return anyValue(values, func(v any) bool { return equal(v, condition) })
	}
	for op, arg := range ops {
		if !operator(values, op, arg, ops) {
			return false
		}
	}
	return true
}

func operator(values []any, op string, arg any, ops map[string]any) bool {
	switch op {
	case "$eq":
		return anyValue(values, func(v any) bool { return equal(v, arg) })
	case "$ne":
		return !anyValue(values, func(v any) bool { return equal(v, arg) })
	case "$gt", "$gte", "$lt", "$lte":
		return anyValue(values, func(v any) bool { return compare(v, arg, op) })
	case "$in":
		options, _ := arg.([]any)
		return anyValue(values, func(v any) bool {
			return anyValue(options, func(o any) bool { return equal(v, o) })
		})
	case "$nin":
		options, _ := arg.([]any)
		return !anyValue(values, func(v any) bool {
			return anyValue(options, func(o any) bool { return equal(v, o) })
		})
	case "$exists":
		want, _ := arg.(bool)
		return (len(values) > 0) == want
	case "$regex":
		pattern, _ := arg.(string)
		if flags, _ := ops["$options"].(string); flags != "" {
			pattern = "(?" + flags + ")" + pattern
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return false
		}
		return anyValue(values, func(v any) bool {
			s, ok := v.(string)
			return ok && re.MatchString(s)
		})
	case "$options":
		return true
	case "$not":
		return !satisfies(values, arg)
	}
	return false
}

// anyValue tests each value, and each element of an array value, as MongoDB does.
func anyValue(values []any, test func(any) bool) bool {
	for _, value := range values {
		if test(value) {
			return true
		}
		if list, ok := value.([]any); ok && slices.ContainsFunc(list, test) {
			return true
		}
	}
	return false
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func equal(a, b any) bool {
	if x, ok := number(a); ok {
		y, ok := number(b)
		return ok && x == y
	}
	return reflect.DeepEqual(normalize(a), normalize(b))
}

// normalize makes decoded JSON comparable regardless of how numbers were decoded.
func normalize(v any) any {
	switch value := v.(type) {
	case json.Number:
		f, _ := value.Float64()
		return f
	case map[string]any:
		out := make(map[string]any, len(value))
		for k, item := range value {
			out[k] = normalize(item)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = normalize(item)
		}
		return out
	}
	return v
}

func compare(a, b any, op string) bool {
	if x, ok := number(a); ok {
		if y, ok := number(b); ok {
			return ordered(x < y, x == y, op)
		}
		return false
	}
	x, ok1 := a.(string)
	y, ok2 := b.(string)
	return ok1 && ok2 && ordered(x < y, x == y, op)
}

func ordered(less, same bool, op string) bool {
	switch op {
	case "$gt":
		return !less && !same
	case "$gte":
		return !less
	case "$lt":
		return less
	default:
		return less || same
	}
}
