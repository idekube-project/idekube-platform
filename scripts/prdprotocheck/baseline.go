package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// A baseline lists the known gaps, one "<kind> <package> <name>" per line; blank lines and # comments are ignored.
type baseline struct {
	path    string
	entries map[string]int // gap key → line
}

func readBaseline(path string) (baseline, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return baseline{}, fmt.Errorf("read baseline: %w", err)
	}
	b := baseline{path: path, entries: map[string]int{}}
	for i, raw := range strings.Split(string(content), "\n") {
		line := i + 1
		text := strings.TrimSpace(raw)
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		fields := strings.Fields(text)
		if len(fields) != 3 || !isGapKind(fields[0]) {
			return baseline{}, fmt.Errorf("%s:%d: want \"<%s|%s|%s|%s> <package> <name>\", got %q",
				path, line, gapUndefined, gapUnqualified, gapPlaceholder, gapDuplicate, text)
		}
		key := strings.Join(fields, " ")
		if first, ok := b.entries[key]; ok {
			return baseline{}, fmt.Errorf("%s:%d: duplicate of line %d", path, line, first)
		}
		b.entries[key] = line
	}
	return b, nil
}

type verdict struct {
	frames []*gap   // gaps in a protocol frame: never accepted, baseline or not
	added  []*gap   // gaps missing from the baseline
	known  []*gap   // gaps listed in the baseline
	stale  []string // baseline keys that no longer occur, in line order
}

func (b baseline) judge(gaps []*gap) verdict {
	var v verdict
	occurring := map[string]bool{}
	for _, g := range gaps {
		occurring[g.key()] = true
		_, listed := b.entries[g.key()]
		switch {
		case g.frame:
			v.frames = append(v.frames, g)
		case listed:
			v.known = append(v.known, g)
		default:
			v.added = append(v.added, g)
		}
	}
	for key := range b.entries {
		if !occurring[key] {
			v.stale = append(v.stale, key)
		}
	}
	slices.SortFunc(v.stale, func(x, y string) int { return b.entries[x] - b.entries[y] })
	return v
}

func (v verdict) failed() bool { return len(v.frames)+len(v.added)+len(v.stale) > 0 }
