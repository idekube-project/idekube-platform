package config

import (
	"cmp"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/invopop/jsonschema"
	jsonvalidator "github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// Problem is one configuration violation, rendered as "<path>: <message> (<hint>)".
type Problem struct {
	Path    string
	Message string
	Hint    string
}

func (p Problem) String() string {
	return p.Path + ": " + p.Message + " (" + p.Hint + ")"
}

// ValidationError lists every problem found in one load.
type ValidationError struct {
	Problems []Problem
}

func (e *ValidationError) Error() string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "invalid configuration (%d problem", len(e.Problems))
	if len(e.Problems) != 1 {
		builder.WriteByte('s')
	}
	builder.WriteString("):")
	for _, problem := range e.Problems {
		builder.WriteString("\n  ")
		builder.WriteString(problem.String())
	}
	return builder.String()
}

func sortProblems(problems []Problem) []Problem {
	slices.SortStableFunc(problems, func(a, b Problem) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Message, b.Message))
	})
	return slices.Compact(problems)
}

// redactor tells whether the value at a rendered path may be printed.
type redactor func(path string) bool

func schemaProblems(err error, schema *jsonschema.Schema, doc map[string]any, sensitive redactor) ([]Problem, error) {
	var validationErr *jsonvalidator.ValidationError
	if !errors.As(err, &validationErr) {
		return nil, fmt.Errorf("validate config: %w", err)
	}
	var problems []Problem
	var visit func(*jsonvalidator.ValidationError)
	visit = func(node *jsonvalidator.ValidationError) {
		if len(node.Causes) == 0 {
			problems = append(problems, describe(node, schema, doc, sensitive)...)
			return
		}
		for _, cause := range node.Causes {
			visit(cause)
		}
	}
	visit(validationErr)
	return problems, nil
}

func describe(node *jsonvalidator.ValidationError, root *jsonschema.Schema, doc map[string]any, sensitive redactor) []Problem {
	tokens := node.InstanceLocation
	path := renderPath(doc, tokens)
	schema := schemaAt(root, tokens)
	value := valueAt(doc, tokens)
	shown := func() string { return display(value, sensitive(path) || isSecret(schema)) }

	switch k := node.ErrorKind.(type) {
	case *kind.AdditionalProperties:
		problems := make([]Problem, 0, len(k.Properties))
		for _, name := range k.Properties {
			problems = append(problems, Problem{
				Path:    renderPath(doc, append(slices.Clip(tokens), name)),
				Message: "unknown key",
				Hint:    unknownKeyHint(name, propertyNames(schema)),
			})
		}
		return problems
	case *kind.Required:
		problems := make([]Problem, 0, len(k.Missing))
		for _, name := range k.Missing {
			hint := "add it"
			if missing := schemaAt(root, append(slices.Clip(tokens), name)); missing != nil && len(missing.Enum) > 0 {
				hint = "add it; " + valueHint(missing)
			}
			problems = append(problems, Problem{
				Path:    renderPath(doc, append(slices.Clip(tokens), name)),
				Message: "is required",
				Hint:    hint,
			})
		}
		return problems
	case *kind.Type:
		return []Problem{{Path: path, Message: fmt.Sprintf("expected %s, got %s", describeType(schema), k.Got), Hint: valueHint(schema)}}
	case *kind.Format:
		reason := "is not valid"
		if k.Err != nil {
			reason = k.Err.Error()
		}
		return []Problem{{Path: path, Message: shown() + " " + reason, Hint: valueHint(schema)}}
	case *kind.Enum:
		return []Problem{{Path: path, Message: shown() + " is not an allowed value", Hint: valueHint(schema)}}
	case *kind.Minimum:
		return []Problem{{Path: path, Message: shown() + " is below the minimum " + ratString(k.Want), Hint: valueHint(schema)}}
	case *kind.Maximum:
		return []Problem{{Path: path, Message: shown() + " is above the maximum " + ratString(k.Want), Hint: valueHint(schema)}}
	case *kind.MinLength:
		return []Problem{{Path: path, Message: fmt.Sprintf("must have at least %d characters", k.Want), Hint: "use a non-empty value"}}
	case *kind.MinItems:
		return []Problem{{Path: path, Message: fmt.Sprintf("must have at least %d items", k.Want), Hint: valueHint(schema)}}
	default:
		return []Problem{{
			Path:    path,
			Message: "violates schema keyword " + strings.Join(node.ErrorKind.KeywordPath(), "/"),
			Hint:    "check the value against the published configuration schema",
		}}
	}
}

func describeType(schema *jsonschema.Schema) string {
	if schema == nil {
		return "a different type"
	}
	switch schema.Format {
	case formatDuration:
		return "a duration string"
	case formatByteSize:
		return "a byte size string"
	case formatCIDR:
		return "a CIDR string"
	}
	switch schema.Type {
	case "object":
		return "a mapping"
	case "array":
		return "a list"
	case "integer":
		return "an integer"
	default:
		return "a " + schema.Type
	}
}

// valueHint suggests a valid value, using the key's default as the example where one exists.
func valueHint(schema *jsonschema.Schema) string {
	if schema == nil {
		return "check the published configuration schema"
	}
	example := func(fallback string) string {
		if text, ok := schema.Default.(string); ok && text != "" {
			return text
		}
		return fallback
	}
	switch {
	case schema.Format == formatDuration:
		return "use a Go duration such as " + example("30s")
	case schema.Format == formatByteSize:
		return "use a whole number with a unit B, KiB, MiB, GiB or TiB, such as " + example("100MiB")
	case schema.Format == formatCIDR:
		return "use an address prefix such as 10.0.0.0/8 or fd00::/8"
	case len(schema.Enum) > 0:
		values := make([]string, 0, len(schema.Enum))
		for _, value := range schema.Enum {
			values = append(values, fmt.Sprint(value))
		}
		return "use one of " + strings.Join(values, ", ")
	}
	switch schema.Type {
	case "boolean":
		return "use true or false"
	case "integer", "number":
		return numberHint(schema)
	case "string":
		if text, ok := schema.Default.(string); ok && text != "" {
			return fmt.Sprintf("use a string such as %q; quote values that YAML would read as another type", text)
		}
		return "use a string; quote values that YAML would read as another type"
	case "array":
		return "use a list"
	case "object":
		return "use a mapping of keys to values; remove the key if it has no settings"
	}
	return "check the published configuration schema"
}

func numberHint(schema *jsonschema.Schema) string {
	noun := "a number"
	if schema.Type == "integer" {
		noun = "a whole number"
	}
	switch {
	case schema.Minimum != "" && schema.Maximum != "":
		return fmt.Sprintf("use %s between %s and %s", noun, schema.Minimum, schema.Maximum)
	case schema.Minimum != "":
		return fmt.Sprintf("use %s of at least %s", noun, schema.Minimum)
	}
	return "use " + noun
}

func unknownKeyHint(name string, allowed []string) string {
	if match, ok := closestKey(name, allowed); ok {
		return fmt.Sprintf("did you mean %q?", match)
	}
	if len(allowed) == 0 {
		return "remove it"
	}
	return "remove it; allowed keys are " + strings.Join(allowed, ", ")
}

func closestKey(name string, candidates []string) (string, bool) {
	best, bestDistance := "", len(name)/3+1
	for _, candidate := range candidates {
		if strings.EqualFold(candidate, name) {
			return candidate, true
		}
		if distance := editDistance(strings.ToLower(name), strings.ToLower(candidate)); distance < bestDistance {
			best, bestDistance = candidate, distance
		}
	}
	return best, best != ""
}

func editDistance(a, b string) int {
	previous := make([]int, len(b)+1)
	current := make([]int, len(b)+1)
	for j := range previous {
		previous[j] = j
	}
	for i := 1; i <= len(a); i++ {
		current[0] = i
		for j := 1; j <= len(b); j++ {
			substitution := previous[j-1]
			if a[i-1] != b[j-1] {
				substitution++
			}
			current[j] = min(previous[j]+1, current[j-1]+1, substitution)
		}
		previous, current = current, previous
	}
	return previous[len(b)]
}

func display(value any, redacted bool) string {
	if redacted {
		return "value"
	}
	if text, ok := value.(string); ok {
		return strconv.Quote(text)
	}
	return fmt.Sprint(value)
}

func ratString(rat *big.Rat) string {
	if rat == nil {
		return "?"
	}
	if rat.IsInt() {
		return rat.Num().String()
	}
	return rat.FloatString(3)
}

// renderPath turns instance tokens into db.session.statementTimeout or plugins[3].mode.
func renderPath(doc map[string]any, tokens []string) string {
	var builder strings.Builder
	var node any = doc
	for _, token := range tokens {
		if list, ok := node.([]any); ok {
			builder.WriteString("[" + token + "]")
			node = nil
			if index, err := strconv.Atoi(token); err == nil && index >= 0 && index < len(list) {
				node = list[index]
			}
			continue
		}
		if builder.Len() > 0 {
			builder.WriteByte('.')
		}
		builder.WriteString(token)
		object, _ := node.(map[string]any)
		node = object[token]
	}
	if builder.Len() == 0 {
		return "(root)"
	}
	return builder.String()
}

func valueAt(doc map[string]any, tokens []string) any {
	var node any = doc
	for _, token := range tokens {
		switch typed := node.(type) {
		case map[string]any:
			node = typed[token]
		case []any:
			index, err := strconv.Atoi(token)
			if err != nil || index < 0 || index >= len(typed) {
				return nil
			}
			node = typed[index]
		default:
			return nil
		}
	}
	return node
}
