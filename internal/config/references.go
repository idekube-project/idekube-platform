package config

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// A reference must be the whole value, so a value is either literal or entirely secret and needs no escaping rules.
func referencePattern() *regexp.Regexp {
	return regexp.MustCompile(`^\$\{(env|file):([^}]*)\}$`)
}

type referenceResolver struct {
	lookupEnv func(string) (string, bool)
	readFile  func(string) ([]byte, error)
	pattern   *regexp.Regexp
	resolved  map[string]bool
	problems  []Problem
}

func resolveReferences(doc map[string]any, source *Source) (resolved map[string]bool, problems []Problem) {
	resolver := &referenceResolver{
		lookupEnv: source.LookupEnv,
		readFile:  source.ReadFile,
		pattern:   referencePattern(),
		resolved:  map[string]bool{},
	}
	for key, value := range doc {
		doc[key] = resolver.walk(value, key)
	}
	return resolver.resolved, resolver.problems
}

func (r *referenceResolver) walk(value any, path string) any {
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			typed[key] = r.walk(item, path+"."+key)
		}
	case []any:
		for i, item := range typed {
			typed[i] = r.walk(item, path+"["+strconv.Itoa(i)+"]")
		}
	case string:
		return r.resolve(typed, path)
	}
	return value
}

func (r *referenceResolver) resolve(text, path string) any {
	match := r.pattern.FindStringSubmatch(text)
	if match == nil {
		if strings.Contains(text, "${env:") || strings.Contains(text, "${file:") {
			r.fail(path, "embeds a ${env:...} or ${file:...} reference inside a longer value", "a reference must be the whole value; put the complete value in the variable or file")
		}
		return text
	}
	scheme, target := match[1], match[2]
	switch scheme {
	case "env":
		if target == "" {
			r.fail(path, "references an empty environment variable name", "use ${env:VARIABLE_NAME}")
			return text
		}
		value, ok := r.lookupEnv(target)
		if !ok {
			r.fail(path, "references environment variable "+target+", which is not set", "set "+target+" or change the reference")
			return text
		}
		r.resolved[path] = true
		return value
	default:
		if !filepath.IsAbs(target) {
			r.fail(path, fmt.Sprintf("references file %q by a relative path", target), "use an absolute path such as ${file:/run/secrets/name}")
			return text
		}
		data, err := r.readFile(target)
		if err != nil {
			r.fail(path, "references a file that cannot be read: "+err.Error(), "make "+target+" readable by the process or change the reference")
			return text
		}
		r.resolved[path] = true
		return strings.TrimRight(string(data), "\r\n")
	}
}

func (r *referenceResolver) fail(path, message, hint string) {
	r.problems = append(r.problems, Problem{Path: path, Message: message, Hint: hint})
}
