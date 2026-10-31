package observability

import (
	"strings"
	"unicode"

	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/idekube-project/idekube-platform/internal/apiannotations"
)

// ActionFromRPC returns the audit action of an RPC: its (idekube.audit_action) option when declared and non-empty,
// otherwise <resource>.<verb> derived from the method name. The first word of the PascalCase name is the verb and the
// remaining words, in snake_case, are the resource (CreateWorkspace -> workspace.create, UpsertIDERule ->
// ide_rule.upsert); a one-word name takes its resource from the service name without a trailing "Service"
// (AuthService.Login -> auth.login).
func ActionFromRPC(method protoreflect.MethodDescriptor) string {
	if action, ok := apiannotations.AuditAction(method); ok && action != "" {
		return action
	}
	words := splitPascalCase(string(method.Name()))
	verb, resource := strings.ToLower(words[0]), words[1:]
	if len(resource) == 0 {
		service := strings.TrimSuffix(string(method.Parent().Name()), "Service")
		resource = splitPascalCase(service)
	}
	return snakeCase(resource) + "." + verb
}

// splitPascalCase keeps acronyms together: IDERules -> IDE, Rules.
func splitPascalCase(name string) []string {
	runes := []rune(name)
	var words []string
	start := 0
	for i := 1; i < len(runes); i++ {
		prev, cur := runes[i-1], runes[i]
		nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
		if unicode.IsUpper(cur) && (unicode.IsLower(prev) || unicode.IsDigit(prev) || unicode.IsUpper(prev) && nextLower) {
			words = append(words, string(runes[start:i]))
			start = i
		}
	}
	return append(words, string(runes[start:]))
}

func snakeCase(words []string) string {
	lower := make([]string, len(words))
	for i, word := range words {
		lower[i] = strings.ToLower(word)
	}
	return strings.Join(lower, "_")
}
