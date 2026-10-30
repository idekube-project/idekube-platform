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

type violation struct {
	pos   token.Position
	table string
}

func (v violation) String() string {
	return fmt.Sprintf("%s: SQL on tenant table %q has no {scope:<team column>} marker; run it through db.Repository with a TenantScope", v.pos, v.table)
}

// skipDir mirrors the go tool, which ignores testdata and directories starting with "." or "_", plus vendored trees.
func skipDir(name string) bool {
	return name == "testdata" || name == "vendor" || name == "node_modules" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

// checkTree parses every non-test Go file under root. Tests are exempt: fixtures may seed and inspect tenant tables
// directly, and no test code ships in a binary.
func checkTree(root string, tenant map[string]bool) ([]violation, error) {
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
		violations = append(violations, checkFile(fset, file, tenant)...)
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

// checkFile inspects each string constant: a single literal or a chain of literals joined with +.
func checkFile(fset *token.FileSet, file *ast.File, tenant map[string]bool) []violation {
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
		if table, found := unscopedTenantTable(text, tenant); found {
			violations = append(violations, violation{pos: fset.Position(expr.Pos()), table: table})
		}
		return false
	})
	return violations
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

func unscopedTenantTable(text string, tenant map[string]bool) (string, bool) {
	tokens := sqlscan.ScanLenient(text)
	if hasScopeMarker(tokens) {
		return "", false
	}
	for _, name := range referencedTables(tokens) {
		if tenant[name] {
			return name, true
		}
	}
	return "", false
}
