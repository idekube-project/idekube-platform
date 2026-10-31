package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/idekube-project/idekube-platform/internal/core/db/sqlscan"
)

// tenantColumn marks a tenant table: every table holding a team's resources carries it.
const tenantColumn = "team_id"

// migrationModule extracts the owning module from <version>_<module>_<description>.up.sql.
var migrationModule = regexp.MustCompile(`^[0-9]+_([a-z][a-z0-9]*)_`)

type tableInfo struct {
	owner  string
	tenant bool
}

// schema maps each table the migrations leave behind to its owning module and tenant flag.
type schema map[string]*tableInfo

func (s schema) tenantTables() map[string]bool {
	out := map[string]bool{}
	for name, t := range s {
		if t.tenant {
			out[name] = true
		}
	}
	return out
}

func (s schema) ownedBy(module string) map[string]bool {
	out := map[string]bool{}
	for name, t := range s {
		if t.owner == module {
			out[name] = true
		}
	}
	return out
}

// loadSchema replays the migrations' DDL in order.
func loadSchema(migrationsDir string) (schema, error) {
	files, err := filepath.Glob(filepath.Join(migrationsDir, "*.up.sql"))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no migrations in %s", migrationsDir)
	}
	sort.Strings(files)
	tables := schema{}
	for _, file := range files {
		m := migrationModule.FindStringSubmatch(filepath.Base(file))
		if m == nil {
			return nil, fmt.Errorf("%s: migration name does not start with <version>_<module>_", file)
		}
		sql, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		tokens, err := sqlscan.Scan(string(sql))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		for _, stmt := range statements(tokens) {
			applyDDL(tables, m[1], stmt)
		}
	}
	return tables, nil
}

func statements(tokens []sqlscan.Token) [][]sqlscan.Token {
	var out [][]sqlscan.Token
	start := 0
	for i, t := range tokens {
		if t.Kind == sqlscan.Punct && t.Text == ";" {
			out = append(out, tokens[start:i])
			start = i + 1
		}
	}
	return append(out, tokens[start:])
}

func isWord(t sqlscan.Token, words ...string) bool {
	if t.Kind != sqlscan.Word {
		return false
	}
	for _, w := range words {
		if strings.EqualFold(t.Text, w) {
			return true
		}
	}
	return false
}

func isPunct(t sqlscan.Token, p string) bool {
	return t.Kind == sqlscan.Punct && t.Text == p
}

// identifier returns the lowercased unquoted name or the exact quoted name, matching PostgreSQL's folding.
func identifier(t sqlscan.Token) (string, bool) {
	switch t.Kind {
	case sqlscan.Word:
		return strings.ToLower(t.Text), true
	case sqlscan.QuotedIdent:
		return t.Text, true
	}
	return "", false
}

// qualifiedName reads [schema.]name at i and returns the unqualified name and the index after it.
func qualifiedName(tokens []sqlscan.Token, i int) (string, int, bool) {
	if i >= len(tokens) {
		return "", i, false
	}
	name, ok := identifier(tokens[i])
	if !ok {
		return "", i, false
	}
	i++
	if i+1 < len(tokens) && isPunct(tokens[i], ".") {
		if last, ok := identifier(tokens[i+1]); ok {
			return last, i + 2, true
		}
	}
	return name, i, true
}

func skipWords(tokens []sqlscan.Token, i int, words ...string) int {
	for i < len(tokens) && isWord(tokens[i], words...) {
		i++
	}
	return i
}

func applyDDL(tables schema, module string, stmt []sqlscan.Token) {
	switch {
	case len(stmt) > 1 && isWord(stmt[0], "CREATE"):
		i := skipWords(stmt, 1, "GLOBAL", "LOCAL", "TEMP", "TEMPORARY", "UNLOGGED")
		if i < len(stmt) && isWord(stmt[i], "TABLE") {
			createTable(tables, module, stmt, skipWords(stmt, i+1, "IF", "NOT", "EXISTS"))
		}
	case len(stmt) > 2 && isWord(stmt[0], "ALTER") && isWord(stmt[1], "TABLE"):
		alterTable(tables, stmt, skipWords(stmt, 2, "IF", "EXISTS", "ONLY"))
	case len(stmt) > 2 && isWord(stmt[0], "DROP") && isWord(stmt[1], "TABLE"):
		for i := skipWords(stmt, 2, "IF", "EXISTS"); i < len(stmt); i++ {
			if name, ok := identifier(stmt[i]); ok && !isWord(stmt[i], "CASCADE", "RESTRICT") && (i+1 >= len(stmt) || !isPunct(stmt[i+1], ".")) {
				delete(tables, name)
			}
		}
	}
}

func createTable(tables schema, module string, stmt []sqlscan.Token, i int) {
	name, i, ok := qualifiedName(stmt, i)
	if !ok || i >= len(stmt) {
		return
	}
	table := tables[name]
	if table == nil {
		table = &tableInfo{owner: module}
		tables[name] = table
	}
	if isWord(stmt[i], "PARTITION") && i+1 < len(stmt) && isWord(stmt[i+1], "OF") {
		if parent, _, ok := qualifiedName(stmt, i+2); ok && tables[parent] != nil && tables[parent].tenant {
			table.tenant = true
		}
		return
	}
	if !isPunct(stmt[i], "(") {
		return
	}
	depth, elementStart := 0, true
	for ; i < len(stmt); i++ {
		t := stmt[i]
		switch {
		case isPunct(t, "("):
			depth++
			elementStart = depth == 1
			continue
		case isPunct(t, ")"):
			depth--
		case depth == 1 && isPunct(t, ","):
			elementStart = true
			continue
		case depth == 1 && elementStart && isWord(t, "LIKE"):
			if parent, _, ok := qualifiedName(stmt, i+1); ok && tables[parent] != nil && tables[parent].tenant {
				table.tenant = true
			}
		case depth == 1 && elementStart:
			if column, ok := identifier(t); ok && column == tenantColumn {
				table.tenant = true
			}
		}
		elementStart = false
	}
}

func alterTable(tables schema, stmt []sqlscan.Token, i int) {
	name, i, ok := qualifiedName(stmt, i)
	if !ok || tables[name] == nil {
		return
	}
	for ; i < len(stmt); i++ {
		switch {
		case isWord(stmt[i], "RENAME") && i+2 < len(stmt) && isWord(stmt[i+1], "TO"):
			if renamed, ok := identifier(stmt[i+2]); ok {
				tables[renamed] = tables[name]
				delete(tables, name)
			}
			return
		case isWord(stmt[i], "ADD"):
			j := skipWords(stmt, i+1, "COLUMN", "IF", "NOT", "EXISTS")
			if j < len(stmt) {
				if column, ok := identifier(stmt[j]); ok && column == tenantColumn {
					tables[name].tenant = true
				}
			}
		}
	}
}
