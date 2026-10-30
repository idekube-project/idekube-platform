package main

import (
	"github.com/idekube-project/idekube-platform/internal/core/db/sqlscan"
)

// tableKeyword reports whether a table name may follow the word, and whether a comma-separated list may follow.
func tableKeyword(t sqlscan.Token) (ok, list bool) {
	switch {
	case isWord(t, "FROM", "USING"):
		return true, true
	case isWord(t, "JOIN", "UPDATE", "INTO", "TABLE", "TRUNCATE", "LOCK", "COPY"):
		return true, false
	}
	return false, false
}

// aliasStop lists words that end a table reference instead of naming its alias.
func aliasStop(t sqlscan.Token) bool {
	return isWord(t, "WHERE", "JOIN", "INNER", "LEFT", "RIGHT", "FULL", "CROSS", "NATURAL", "ON", "USING", "GROUP",
		"ORDER", "LIMIT", "OFFSET", "FOR", "WINDOW", "HAVING", "UNION", "EXCEPT", "INTERSECT", "RETURNING", "SET",
		"VALUES", "TABLESAMPLE", "FETCH", "DEFAULT", "SELECT", "OVERRIDING", "DO", "WITH", "IN", "NOWAIT")
}

// referencedTables returns the names that SQL text uses as tables, in order of appearance.
func referencedTables(tokens []sqlscan.Token) []string {
	var names []string
	for i, t := range tokens {
		ok, list := tableKeyword(t)
		if !ok {
			continue
		}
		j := i + 1
		for {
			j = skipWords(tokens, j, "ONLY", "LATERAL", "TABLE")
			name, next, ok := qualifiedName(tokens, j)
			if !ok {
				break
			}
			names = append(names, name)
			if !list {
				break
			}
			j = skipAlias(tokens, next)
			if j >= len(tokens) || !isPunct(tokens[j], ",") {
				break
			}
			j++
		}
	}
	return names
}

func skipAlias(tokens []sqlscan.Token, i int) int {
	if i < len(tokens) && isWord(tokens[i], "AS") {
		i++
	}
	if i < len(tokens) && !aliasStop(tokens[i]) {
		if _, ok := identifier(tokens[i]); ok {
			i++
		}
	}
	if i < len(tokens) && isPunct(tokens[i], "(") {
		for depth := 0; i < len(tokens); i++ {
			if isPunct(tokens[i], "(") {
				depth++
			} else if isPunct(tokens[i], ")") {
				depth--
				if depth == 0 {
					return i + 1
				}
			}
		}
	}
	return i
}

func hasScopeMarker(tokens []sqlscan.Token) bool {
	for _, t := range tokens {
		if t.Kind == sqlscan.ScopeMarker {
			return true
		}
	}
	return false
}
