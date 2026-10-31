package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"slices"
)

const shardLeaseStore = "ShardLeaseStore"

// leaseStoreUsers are the packages, besides tests, that may name db.ShardLeaseStore or call its methods. Process
// assembly may still construct the store and hand it to runtime without naming its type.
func leaseStoreUsers() []string {
	return []string{"internal/core/db", "internal/core/runtime"}
}

// checkLeaseCallers type-checks every other package that imports internal/core/db and reports references to
// db.ShardLeaseStore and calls of its methods, through the interface or any db type that implements it.
func checkLeaseCallers(dir, module string, packages []goPackage) ([]violation, error) {
	dbPath := module + "/internal/core/db"
	var candidates []goPackage
	for _, pkg := range packages {
		rel := classify(module, pkg.ImportPath).rel
		if slices.ContainsFunc(leaseStoreUsers(), func(allowed string) bool { return within(rel, allowed) }) {
			continue
		}
		if slices.Contains(pkg.Imports, dbPath) {
			candidates = append(candidates, pkg)
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	paths := make([]string, 0, len(candidates))
	for _, pkg := range candidates {
		paths = append(paths, pkg.ImportPath)
	}
	exported, err := goList(dir, append([]string{"-export", "-deps"}, paths...)...)
	if err != nil {
		return nil, err
	}
	exports := map[string]string{}
	for _, pkg := range exported {
		exports[pkg.ImportPath] = pkg.Export
	}
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		file, ok := exports[path]
		if !ok || file == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(file)
	})
	var violations []violation
	for _, pkg := range candidates {
		found, err := leaseReferences(fset, imp, dbPath, pkg)
		if err != nil {
			return nil, err
		}
		violations = append(violations, found...)
	}
	return violations, nil
}

func leaseReferences(fset *token.FileSet, imp types.Importer, dbPath string, pkg goPackage) ([]violation, error) {
	if len(pkg.CgoFiles) > 0 {
		return nil, fmt.Errorf("package %s uses cgo, which the lease caller check cannot type-check", pkg.ImportPath)
	}
	var files []*ast.File
	for _, name := range pkg.GoFiles {
		file, err := parser.ParseFile(fset, filepath.Join(pkg.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
	checked, err := (&types.Config{Importer: imp}).Check(pkg.ImportPath, fset, files, info)
	if err != nil {
		return nil, fmt.Errorf("type-check %s: %w", pkg.ImportPath, err)
	}
	var store *types.TypeName
	for _, imported := range checked.Imports() {
		if imported.Path() == dbPath {
			store, _ = imported.Scope().Lookup(shardLeaseStore).(*types.TypeName)
		}
	}
	if store == nil {
		return nil, nil
	}
	contract, ok := store.Type().Underlying().(*types.Interface)
	if !ok {
		return nil, errors.New("db." + shardLeaseStore + " is not an interface")
	}
	var violations []violation
	for ident, obj := range info.Uses {
		if obj == store {
			violations = append(violations, violation{pos: fset.Position(ident.Pos()), message: "only internal/core/runtime may use db." + shardLeaseStore})
		}
	}
	for selector, selection := range info.Selections {
		method, ok := selection.Obj().(*types.Func)
		if !ok || selection.Kind() == types.FieldVal || method.Pkg() == nil || method.Pkg().Path() != dbPath || !declares(contract, method.Name()) {
			continue
		}
		receiver := selection.Recv()
		if types.Implements(receiver, contract) || types.Implements(types.NewPointer(receiver), contract) {
			violations = append(violations, violation{
				pos:     fset.Position(selector.Sel.Pos()),
				message: fmt.Sprintf("only internal/core/runtime may call db.%s.%s", shardLeaseStore, method.Name()),
			})
		}
	}
	return violations, nil
}

func declares(contract *types.Interface, name string) bool {
	for i := range contract.NumMethods() {
		if contract.Method(i).Name() == name {
			return true
		}
	}
	return false
}
