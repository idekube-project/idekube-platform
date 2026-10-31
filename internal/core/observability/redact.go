package observability

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
)

const (
	RedactedValue = "[REDACTED]"

	sensitiveWords = "password|token|secret|authorization|cookie|credential|private[_-]?key"
)

var (
	sensitiveKeyPattern = regexp.MustCompile(`(?i)` + sensitiveWords)
	jwtPattern          = regexp.MustCompile(`eyJ[A-Za-z0-9_-]*\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*`)
	secretPairPattern   = regexp.MustCompile(`(?i)([a-z0-9_.-]*(?:` + sensitiveWords + `)[a-z0-9_.-]*["']?\s*[:=]\s*)("[^"]*"|'[^']*'|\[?(?:bearer|basic)\s+[^\s"'&,;]+|[^\s"'&,;]+)`)
	bearerPattern       = regexp.MustCompile(`(?i)(\bbearer\s+)[A-Za-z0-9._~+/=-]+`)
	cookieHeaderPattern = regexp.MustCompile(`(?i)(\b(?:set-)?cookie\s*:\s*)[^\r\n]*`)
	urlPasswordPattern  = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^/\s:@]*:)[^/\s@]+@`)
)

// RedactAttr is the platform's only redaction rule set and doubles as slog.HandlerOptions.ReplaceAttr:
// attributes whose key or enclosing group names a secret become RedactedValue, and secrets embedded in
// string values (JWTs, key=value pairs, cookie headers, bearer credentials, URL passwords) are replaced in place.
func RedactAttr(groups []string, a slog.Attr) slog.Attr {
	if isSensitiveKey(a.Key) || slices.ContainsFunc(groups, isSensitiveKey) {
		return slog.String(a.Key, RedactedValue)
	}
	a.Value = redactValue(a.Value)
	return a
}

func isSensitiveKey(key string) bool {
	return sensitiveKeyPattern.MatchString(key)
}

func redactValue(v slog.Value) slog.Value {
	v = v.Resolve()
	switch v.Kind() {
	case slog.KindString:
		return slog.StringValue(redactString(v.String()))
	case slog.KindGroup:
		members := v.Group()
		redacted := make([]slog.Attr, len(members))
		for i, member := range members {
			redacted[i] = RedactAttr(nil, member)
		}
		return slog.GroupValue(redacted...)
	case slog.KindAny:
		return slog.AnyValue(redactAny(v.Any()))
	default:
		return v
	}
}

func redactString(s string) string {
	if strings.Contains(s, "eyJ") {
		s = jwtPattern.ReplaceAllString(s, RedactedValue)
	}
	if strings.Contains(s, "://") {
		s = urlPasswordPattern.ReplaceAllString(s, "${1}"+RedactedValue+"@")
	}
	if containsFold(s, "bearer") {
		s = bearerPattern.ReplaceAllString(s, "${1}"+RedactedValue)
	}
	if containsFold(s, "cookie") {
		s = cookieHeaderPattern.ReplaceAllString(s, "${1}"+RedactedValue)
	}
	if sensitiveKeyPattern.MatchString(s) {
		s = secretPairPattern.ReplaceAllString(s, "${1}"+RedactedValue)
	}
	return s
}

func containsFold(s, substr string) bool {
	for i := 0; i+len(substr) <= len(s); i++ {
		if strings.EqualFold(s[i:i+len(substr)], substr) {
			return true
		}
	}
	return false
}

// redactAny round-trips arbitrary values through JSON so struct fields and map keys get the same key rules as attributes.
func redactAny(value any) any {
	switch value := value.(type) {
	case nil:
		return nil
	case error:
		return redactString(value.Error())
	}
	tree, err := toJSONTree(value)
	if err != nil {
		// The JSON handler reports the same marshal error in place of the value, so nothing leaks.
		return value
	}
	return redactTree(tree)
}

func toJSONTree(value any) (any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var tree any
	if err := decoder.Decode(&tree); err != nil {
		return nil, err
	}
	return tree, nil
}

func redactTree(value any) any {
	switch value := value.(type) {
	case map[string]any:
		redacted := make(map[string]any, len(value))
		for key, member := range value {
			if isSensitiveKey(key) {
				redacted[key] = RedactedValue
				continue
			}
			redacted[key] = redactTree(member)
		}
		return redacted
	case []any:
		redacted := make([]any, len(value))
		for i, member := range value {
			redacted[i] = redactTree(member)
		}
		return redacted
	case string:
		return redactString(value)
	default:
		return value
	}
}

// redactDetails applies the attribute rules to audit details after normalizing them to their JSON form.
func redactDetails(details map[string]any) (map[string]any, error) {
	if len(details) == 0 {
		return nil, nil
	}
	tree, err := toJSONTree(details)
	if err != nil {
		return nil, fmt.Errorf("observability: encode audit details: %w", err)
	}
	redacted, ok := redactTree(tree).(map[string]any)
	if !ok {
		return nil, fmt.Errorf("observability: audit details encode to %T, want an object", tree)
	}
	return redacted, nil
}
