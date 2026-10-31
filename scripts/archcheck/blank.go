package main

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
)

// skipDir mirrors the go tool, which ignores testdata and directories starting with "." or "_", plus vendored trees.
func skipDir(name string) bool {
	return name == "testdata" || name == "vendor" || name == "node_modules" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

// checkBlankImports reports every blank import of a package under plugins/ in any Go file, tests and build-tagged
// files included: builtins are registered explicitly by process assembly, never by import side effects.
func checkBlankImports(root, module string) ([]violation, error) {
	pluginsPath := module + "/plugins"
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
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if spec.Name != nil && spec.Name.Name == "_" && within(imported, pluginsPath) {
				violations = append(violations, violation{
					pos:     fset.Position(spec.Pos()),
					message: "blank import of " + imported + "; register builtin plugins explicitly in process assembly",
				})
			}
		}
		return nil
	})
	return violations, err
}
