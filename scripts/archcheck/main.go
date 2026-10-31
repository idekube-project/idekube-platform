// Command archcheck enforces the module dependency rules that golangci-lint's depguard cannot express: the layering
// of internal/core modules (including the generated layer and plugin bindings), module import cycles, blank imports
// of plugins, and the callers of db.ShardLeaseStore. Only non-test code is subject to the layering and caller rules.
//
// Usage: archcheck <module-root>
package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

const (
	exitViolations = 1
	exitUsage      = 2
)

func main() {
	code, err := run(os.Args[1:], os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "archcheck:", err)
	}
	os.Exit(code)
}

func run(args []string, stdout io.Writer) (int, error) {
	if len(args) != 1 {
		return exitUsage, errors.New("usage: archcheck <module-root>")
	}
	violations, err := check(args[0])
	if err != nil {
		return exitViolations, err
	}
	for _, v := range violations {
		if _, err := fmt.Fprintln(stdout, v); err != nil {
			return exitViolations, fmt.Errorf("write report: %w", err)
		}
	}
	if len(violations) > 0 {
		return exitViolations, fmt.Errorf("%d violation(s)", len(violations))
	}
	return 0, nil
}

func check(root string) ([]violation, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	module, err := modulePath(root)
	if err != nil {
		return nil, err
	}
	packages, err := goList(root, "./...")
	if err != nil {
		return nil, err
	}
	violations := checkLayers(module, packages)
	blank, err := checkBlankImports(root, module)
	if err != nil {
		return nil, err
	}
	leases, err := checkLeaseCallers(root, module, packages)
	if err != nil {
		return nil, err
	}
	violations = append(append(violations, blank...), leases...)
	for i := range violations {
		if rel, err := filepath.Rel(root, violations[i].pos.Filename); err == nil && violations[i].pos.Filename != "" {
			violations[i].pos.Filename = filepath.ToSlash(rel)
		}
	}
	sort.Slice(violations, func(i, j int) bool {
		a, b := violations[i], violations[j]
		return cmp.Or(
			cmp.Compare(a.pos.Filename, b.pos.Filename),
			cmp.Compare(a.pos.Line, b.pos.Line),
			cmp.Compare(a.pos.Column, b.pos.Column),
			cmp.Compare(a.message, b.message),
		) < 0
	})
	return violations, nil
}
