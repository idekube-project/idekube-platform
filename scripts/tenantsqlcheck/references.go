package main

import (
	"github.com/idekube-project/idekube-platform/internal/core/db/sqlscan"
)

type tableRef struct {
	schema, name string
	// insertTarget is the table of INSERT INTO: the row carries its team_id as a value, so it needs no scope marker.
	insertTarget bool
}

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

// referencedTables returns every name that text could use as a table, in order of appearance. It deliberately
// over-approximates, so SQL assembled from fragments is still caught.
func referencedTables(tokens []sqlscan.Token) []tableRef {
	var refs []tableRef
	for i, t := range tokens {
		ok, list := tableKeyword(t)
		if !ok {
			continue
		}
		insert := isWord(t, "INTO") && i > 0 && isWord(tokens[i-1], "INSERT")
		refs = append(refs, tableList(tokens, i+1, list, false, insert)...)
	}
	return refs
}

// tableList reads the table name, or with list the comma-separated names, starting at i. With skipFunctions a name
// followed by "(" is a function call such as unnest(...) and ends the list.
func tableList(tokens []sqlscan.Token, i int, list, skipFunctions, insert bool) []tableRef {
	var refs []tableRef
	for {
		i = skipWords(tokens, i, "ONLY", "LATERAL", "TABLE")
		schema, name, next, ok := schemaQualifiedName(tokens, i)
		if !ok {
			return refs
		}
		if skipFunctions && next < len(tokens) && isPunct(tokens[next], "(") {
			return refs
		}
		refs = append(refs, tableRef{schema: schema, name: name, insertTarget: insert})
		if !list {
			return refs
		}
		i = skipAlias(tokens, next)
		if i >= len(tokens) || !isPunct(tokens[i], ",") {
			return refs
		}
		i++
	}
}

func schemaQualifiedName(tokens []sqlscan.Token, i int) (schema, name string, next int, ok bool) {
	if i >= len(tokens) {
		return "", "", i, false
	}
	first, ok := identifier(tokens[i])
	if !ok {
		return "", "", i, false
	}
	if i+2 < len(tokens) && isPunct(tokens[i+1], ".") {
		if last, ok := identifier(tokens[i+2]); ok {
			return first, last, i + 3, true
		}
	}
	return "", first, i + 1, true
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

// statementTables returns the tables that complete SQL statements in text name, recognizing table keywords only where
// a statement puts them: FROM, JOIN, and USING in a query, INSERT and MERGE targets, and UPDATE, TRUNCATE, LOCK, COPY,
// and TABLE at the start of a statement. Prose such as "set writeback lock timeout" names no table. A text that starts
// with FROM or JOIN is a fragment of a query.
func statementTables(tokens []sqlscan.Token) []tableRef {
	var refs []tableRef
	query := []bool{len(tokens) > 0 && isWord(tokens[0], "FROM", "JOIN")}
	for i, t := range tokens {
		depth := len(query) - 1
		start := i == 0 || isPunct(tokens[i-1], "(") || isPunct(tokens[i-1], ")") || isPunct(tokens[i-1], ";")
		switch {
		case isPunct(t, "("):
			query = append(query, false)
		case isPunct(t, ")"):
			if depth > 0 {
				query = query[:depth]
			}
		case isPunct(t, ";"):
			query[depth] = false
		case isWord(t, "SELECT"), start && isWord(t, "DELETE", "MERGE"):
			query[depth] = true
		case query[depth] && isWord(t, "FROM", "USING") && (i == 0 || !isWord(tokens[i-1], "DISTINCT")):
			refs = append(refs, tableList(tokens, i+1, true, true, false)...)
		case query[depth] && isWord(t, "JOIN"):
			refs = append(refs, tableList(tokens, i+1, false, true, false)...)
		case isWord(t, "INTO") && i > 0 && isWord(tokens[i-1], "INSERT", "MERGE"):
			refs = append(refs, tableList(tokens, i+1, false, false, isWord(tokens[i-1], "INSERT"))...)
		case start && isWord(t, "UPDATE", "TRUNCATE", "LOCK", "COPY", "TABLE"):
			refs = append(refs, tableList(tokens, i+1, false, false, false)...)
		}
	}
	return refs
}

// cteNames returns the names a WITH clause defines: <name> AS [[NOT] MATERIALIZED] ( and <name> (<columns>) AS (.
func cteNames(tokens []sqlscan.Token) map[string]bool {
	names := map[string]bool{}
	for i := range tokens {
		name, ok := identifier(tokens[i])
		if !ok || isWord(tokens[i], "AS") {
			continue
		}
		j := i + 1
		if j < len(tokens) && isPunct(tokens[j], "(") {
			j = skipAlias(tokens, j)
		}
		if j >= len(tokens) || !isWord(tokens[j], "AS") {
			continue
		}
		j = skipWords(tokens, j+1, "NOT", "MATERIALIZED")
		if j < len(tokens) && isPunct(tokens[j], "(") && (i == 0 || isWord(tokens[i-1], "WITH", "RECURSIVE") || isPunct(tokens[i-1], ",")) {
			names[name] = true
		}
	}
	return names
}

func hasScopeMarker(tokens []sqlscan.Token) bool {
	for _, t := range tokens {
		if t.Kind == sqlscan.ScopeMarker {
			return true
		}
	}
	return false
}
