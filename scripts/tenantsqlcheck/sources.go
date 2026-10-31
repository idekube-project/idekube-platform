package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/idekube-project/idekube-platform/internal/core/db/sqlscan"
)

type rule string

const (
	ruleTenantScope    rule = "tenant-scope"
	ruleDBOwnTables    rule = "db-own-tables"
	ruleDBPrivate      rule = "db-private-tables"
	dbModule                = "db"
	systemSchemaPrefix      = "pg_"
)

type violation struct {
	pos   token.Position
	table string
	rule  rule
}

func (v violation) String() string {
	switch v.rule {
	case ruleDBOwnTables:
		return fmt.Sprintf("%s: [%s] SQL in the db package names table %q, which no db migration creates; db must not name another module's tables", v.pos, v.rule, v.table)
	case ruleDBPrivate:
		return fmt.Sprintf("%s: [%s] SQL outside the db package names table %q; only db's stores and fences may name it", v.pos, v.rule, v.table)
	}
	return fmt.Sprintf("%s: [%s] SQL on tenant table %q has no {scope:<team column>} marker; run it through db.Repository with a TenantScope", v.pos, v.rule, v.table)
}

// rules holds what the checks need to know about the schema and where the db package lives.
type rules struct {
	tenant  map[string]bool
	dbOwned map[string]bool
	private map[string]bool
	dbDir   string
}

// skipDir mirrors the go tool, which ignores testdata and directories starting with "." or "_", plus vendored trees.
func skipDir(name string) bool {
	return name == "testdata" || name == "vendor" || name == "node_modules" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

// checkTree parses every non-test Go file under root. Tests are exempt: fixtures may seed and inspect tables directly,
// and no test code ships in a binary.
func checkTree(root string, r rules) ([]violation, error) {
	var violations []violation
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && skipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		inDB, err := within(r.dbDir, path)
		if err != nil {
			return err
		}
		violations = append(violations, checkFile(fset, file, r, inDB)...)
		return nil
	})
	sort.Slice(violations, func(i, j int) bool {
		a, b := violations[i].pos, violations[j].pos
		if a.Filename != b.Filename {
			return a.Filename < b.Filename
		}
		return a.Offset < b.Offset
	})
	return violations, err
}

func within(dir, path string) (bool, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return false, err
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(absDir, absPath)
	if err != nil {
		return false, nil
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)), nil
}

// checkFile inspects each string constant: a single literal or a chain of literals joined with +.
func checkFile(fset *token.FileSet, file *ast.File, r rules, inDB bool) []violation {
	var violations []violation
	ast.Inspect(file, func(n ast.Node) bool {
		expr, ok := n.(ast.Expr)
		if !ok {
			return true
		}
		text, ok := constantString(expr)
		if !ok {
			return true
		}
		pos := fset.Position(expr.Pos())
		for _, v := range checkText(text, r, inDB) {
			v.pos = pos
			violations = append(violations, v)
		}
		return false
	})
	return violations
}

func checkText(text string, r rules, inDB bool) []violation {
	tokens := sqlscan.ScanLenient(text)
	var out []violation
	if table, found := unscopedTenantTable(tokens, r.tenant); found {
		out = append(out, violation{table: table, rule: ruleTenantScope})
	}
	if inDB {
		if table, found := foreignTable(tokens, r.dbOwned); found {
			out = append(out, violation{table: table, rule: ruleDBOwnTables})
		}
		return out
	}
	for _, ref := range referencedTables(tokens) {
		if r.private[ref.name] {
			return append(out, violation{table: ref.name, rule: ruleDBPrivate})
		}
	}
	return out
}

func constantString(expr ast.Expr) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(e.Value)
		return s, err == nil
	case *ast.ParenExpr:
		return constantString(e.X)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		left, ok := constantString(e.X)
		if !ok {
			return "", false
		}
		right, ok := constantString(e.Y)
		return left + right, ok
	}
	return "", false
}

// unscopedTenantTable finds a tenant table that the text reads or changes without a scope marker. Rows inserted with
// INSERT ... VALUES carry their team_id as a value and need none; the reading part of INSERT ... SELECT does.
func unscopedTenantTable(tokens []sqlscan.Token, tenant map[string]bool) (string, bool) {
	if hasScopeMarker(tokens) {
		return "", false
	}
	for _, ref := range referencedTables(tokens) {
		if tenant[ref.name] && !ref.insertTarget {
			return ref.name, true
		}
	}
	return "", false
}

// foreignTable finds a table that db SQL names although no db migration creates it; system catalogs and the
// statement's own CTEs are not tables of any module.
func foreignTable(tokens []sqlscan.Token, owned map[string]bool) (string, bool) {
	ctes := cteNames(tokens)
	for _, ref := range statementTables(tokens) {
		if owned[ref.name] || ctes[ref.name] || strings.HasPrefix(ref.name, systemSchemaPrefix) || ref.schema == "information_schema" {
			continue
		}
		return ref.name, true
	}
	return "", false
}
