package main

import (
	"fmt"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strings"
)

type packageKind int

const (
	kindExternal packageKind = iota
	kindCore
	// kindGenerated is internal/gen and the leaf helpers treated like it: below every core module.
	kindGenerated
	// kindBinding is a generated <pkg>plugin subpackage of internal/gen: it belongs to the plugin layer.
	kindBinding
	kindAssembly
	kindOtherInternal
	kindPlugins
	kindOther
)

type classified struct {
	kind   packageKind
	rel    string
	module string
}

// coreLayers ranks every module under internal/core. A module may import modules of a lower rank; modules of
// equal rank only along sameLayerEdges. L0 is internally ordered db < crypto < observability library < plugin.
func coreLayers() map[string]int {
	return map[string]int{
		"db":                    0,
		"crypto":                1,
		"observability":         2,
		"plugin":                3,
		"iam":                   10,
		"tenancy":               20,
		"runtime":               30,
		"scm":                   30,
		"storage":               40,
		"workspace":             50,
		"gateway":               60,
		"observability/service": 60,
	}
}

func sameLayerEdges() map[string][]string {
	return map[string][]string{"gateway": {"observability/service"}}
}

func layerName(module string) string {
	rank, ok := coreLayers()[module]
	if !ok {
		return "unknown module " + module
	}
	return fmt.Sprintf("L%d %s", rank/10, module)
}

func leafHelpers() []string {
	return []string{"internal/apiannotations", "internal/version"}
}

func assemblyPackages() []string {
	return []string{"internal/bootstrap", "internal/server", "internal/controller", "internal/gateway", "internal/agent", "internal/supervisor"}
}

func within(rel, dir string) bool {
	return rel == dir || strings.HasPrefix(rel, dir+"/")
}

func classify(module, importPath string) classified {
	if !within(importPath, module) {
		return classified{kind: kindExternal}
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(importPath, module), "/")
	c := classified{rel: rel}
	switch {
	case within(rel, "internal/core/observability/service"):
		c.kind, c.module = kindCore, "observability/service"
	case within(rel, "internal/core"):
		c.kind = kindCore
		c.module, _, _ = strings.Cut(strings.TrimPrefix(rel, "internal/core/"), "/")
	case within(rel, "internal/gen"):
		c.kind = kindGenerated
		if regexp.MustCompile(`^[a-z][a-z0-9]*v[0-9]+plugin$`).MatchString(path.Base(rel)) {
			c.kind = kindBinding
		}
	case slices.ContainsFunc(leafHelpers(), func(dir string) bool { return within(rel, dir) }):
		c.kind = kindGenerated
	case slices.ContainsFunc(assemblyPackages(), func(dir string) bool { return within(rel, dir) }):
		c.kind = kindAssembly
	case within(rel, "internal"):
		c.kind = kindOtherInternal
	case within(rel, "plugins"):
		c.kind = kindPlugins
	default:
		c.kind = kindOther
	}
	return c
}

type violation struct {
	pos     token.Position
	message string
}

func (v violation) String() string {
	if v.pos.Filename == "" {
		return v.message
	}
	return v.pos.String() + ": " + v.message
}

// checkLayers applies the module layering to the non-test imports of every package and reports module cycles.
func checkLayers(module string, packages []goPackage) []violation {
	var violations []violation
	graph := map[string]map[string]bool{}
	for _, pkg := range packages {
		from := classify(module, pkg.ImportPath)
		if from.kind == kindCore {
			if _, known := coreLayers()[from.module]; !known {
				violations = append(violations, violation{message: fmt.Sprintf("%s: unknown core module %q; add it to the module layer table", from.rel, from.module)})
				continue
			}
		}
		for _, imported := range pkg.Imports {
			to := classify(module, imported)
			if to.kind == kindExternal {
				continue
			}
			if reason := importRule(from, to); reason != "" {
				violations = append(violations, violation{message: fmt.Sprintf("%s imports %s: %s", from.rel, to.rel, reason)})
			}
			if from.kind == kindCore && to.kind == kindCore && from.module != to.module {
				if graph[from.module] == nil {
					graph[from.module] = map[string]bool{}
				}
				graph[from.module][to.module] = true
			}
		}
	}
	for _, cycle := range moduleCycles(graph) {
		violations = append(violations, violation{message: "module import cycle among " + strings.Join(cycle, ", ")})
	}
	return violations
}

// importRule returns why from may not import to, or "" when it may.
func importRule(from, to classified) string {
	switch from.kind {
	case kindGenerated:
		if to.kind != kindGenerated {
			return "generated code and leaf helpers must not depend on any internal/core, assembly, or plugin package"
		}
	case kindBinding:
		if to.kind != kindGenerated && to.rel != "internal/core/plugin" {
			return "a generated plugin binding may import only generated code and internal/core/plugin"
		}
	case kindCore:
		return coreImportRule(from, to)
	}
	return ""
}

func coreImportRule(from, to classified) string {
	switch to.kind {
	case kindGenerated:
		return ""
	case kindBinding:
		return "plugin bindings are for process assembly; core modules receive the decorated client interface"
	case kindAssembly, kindOtherInternal, kindOther:
		return "internal/core may import only core modules, generated code, and leaf helpers"
	case kindPlugins:
		return "internal/core must not depend on concrete plugins"
	}
	if from.module == to.module {
		return ""
	}
	layers := coreLayers()
	toRank, known := layers[to.module]
	if !known {
		return fmt.Sprintf("unknown core module %q", to.module)
	}
	fromRank := layers[from.module]
	switch {
	case toRank < fromRank:
		return ""
	case toRank == fromRank && slices.Contains(sameLayerEdges()[from.module], to.module):
		return ""
	case toRank == fromRank:
		return fmt.Sprintf("%s and %s share a layer and %s -> %s is not a declared same-layer edge", layerName(from.module), layerName(to.module), from.module, to.module)
	}
	return fmt.Sprintf("%s must not import the upper %s", layerName(from.module), layerName(to.module))
}

// moduleCycles returns the modules of each strongly connected component of more than one module.
func moduleCycles(graph map[string]map[string]bool) [][]string {
	var nodes []string
	for node := range graph {
		nodes = append(nodes, node)
	}
	slices.Sort(nodes)
	index, low := map[string]int{}, map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	var cycles [][]string
	next := 0
	var connect func(string)
	connect = func(v string) {
		index[v], low[v] = next, next
		next++
		stack = append(stack, v)
		onStack[v] = true
		var successors []string
		for w := range graph[v] {
			successors = append(successors, w)
		}
		slices.Sort(successors)
		for _, w := range successors {
			if _, seen := index[w]; !seen {
				connect(w)
				low[v] = min(low[v], low[w])
			} else if onStack[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] != index[v] {
			return
		}
		var component []string
		for {
			w := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[w] = false
			component = append(component, w)
			if w == v {
				break
			}
		}
		if len(component) > 1 {
			slices.Sort(component)
			cycles = append(cycles, component)
		}
	}
	for _, node := range nodes {
		if _, seen := index[node]; !seen {
			connect(node)
		}
	}
	return cycles
}
