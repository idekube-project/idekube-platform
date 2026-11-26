package archtest

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type testGroup struct {
	Prefix   string   `json:"prefix"`
	Backend  []string `json:"backend"`
	Frontend []string `json:"frontend"`
}

func loadTestGroups(t *testing.T) map[string]testGroup {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "..", "scripts", "test", "groups.json"))
	if err != nil {
		t.Fatal(err)
	}
	var groups map[string]testGroup
	if err := json.Unmarshal(raw, &groups); err != nil {
		t.Fatal(err)
	}
	if len(groups) == 0 {
		t.Fatal("scripts/test/groups.json defines no groups")
	}
	return groups
}

func matchesBackendPattern(relDir, pattern string) bool {
	p := strings.TrimPrefix(pattern, "./")
	if base, ok := strings.CutSuffix(p, "/..."); ok {
		return relDir == base || strings.HasPrefix(relDir, base+"/")
	}
	return relDir == p
}

func matchesFrontendPattern(relFile, pattern string) bool {
	if strings.HasSuffix(pattern, "/") {
		return strings.HasPrefix(relFile, pattern)
	}
	return relFile == pattern
}

// Every test across backend, frontend and e2e belongs to one declared
// subsystem in scripts/test/groups.json so a change in one subsystem can run
// its own tests without running the entire suite.
func TestEveryTestBelongsToASubsystem(t *testing.T) {
	groups := loadTestGroups(t)

	// 1. Every backend package with tests (outside backend/tests) matches exactly one group.
	pkgs := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if entry.IsDir() && (rel == "gen" || rel == "tests" || entry.Name() == "testdata") {
			return filepath.SkipDir
		}
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), "_test.go") {
			pkgs[filepath.ToSlash(filepath.Dir(rel))] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for pkg := range pkgs {
		var matched []string
		for name, g := range groups {
			for _, pat := range g.Backend {
				if matchesBackendPattern(pkg, pat) {
					matched = append(matched, name)
					break
				}
			}
		}
		if len(matched) != 1 {
			t.Errorf("backend package %s matches groups %v; assign it to exactly one group in scripts/test/groups.json", pkg, matched)
		}
	}

	// 2. Every Test* function in backend/tests/ carries a declared Test<Group>_ prefix.
	var prefixes []string
	for _, g := range groups {
		prefixes = append(prefixes, g.Prefix)
	}
	entries, err := os.ReadDir(filepath.Join(root, "tests"))
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(root, "tests", entry.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") || fn.Name.Name == "TestMain" {
				continue
			}
			var matched []string
			for _, prefix := range prefixes {
				if strings.HasPrefix(fn.Name.Name, prefix) {
					matched = append(matched, prefix)
				}
			}
			if len(matched) != 1 {
				t.Errorf("backend/tests/%s: %s must start with one of %v", entry.Name(), fn.Name.Name, prefixes)
			}
		}
	}

	// 3. Every frontend test file belongs to exactly one group.
	frontendRoot := filepath.Join(root, "..", "frontend")
	err = filepath.WalkDir(filepath.Join(frontendRoot, "src"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(entry.Name(), ".test.ts") {
			return err
		}
		rel, _ := filepath.Rel(frontendRoot, path)
		rel = filepath.ToSlash(rel)
		var matched []string
		for name, g := range groups {
			for _, pat := range g.Frontend {
				if matchesFrontendPattern(rel, pat) {
					matched = append(matched, name)
					break
				}
			}
		}
		if len(matched) != 1 {
			t.Errorf("frontend/%s matches groups %v; assign it to exactly one group in scripts/test/groups.json", rel, matched)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// 4. Every E2E test declares exactly one subsystem tag, only known tags,
	// and marks every extra-infrastructure test as @extended.
	e2eRoot := filepath.Join(root, "..", "e2e", "specs")
	specs, err := os.ReadDir(e2eRoot)
	if err != nil {
		t.Fatal(err)
	}
	infraTags := []string{"@services", "@multi-worker", "@canvas", "@zitadel", "@chaos", "@internet"}
	testCall := regexp.MustCompile(`(?m)^\s*test(?:\.(?:skip|fixme|only))?\s*\(`)
	for _, spec := range specs {
		if spec.IsDir() || !strings.HasSuffix(spec.Name(), ".spec.ts") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(e2eRoot, spec.Name()))
		if err != nil {
			t.Fatal(err)
		}
		src := string(raw)
		calls := testCall.FindAllStringIndex(src, -1)
		if len(calls) == 0 {
			t.Errorf("e2e/specs/%s defines no tests", spec.Name())
		}
		for _, loc := range calls {
			tags, ok := parseE2ETestTags(src, loc[1])
			if !ok {
				t.Errorf("e2e/specs/%s: test(...) is missing { tag: [...] }", spec.Name())
				continue
			}
			var subsys []string
			hasExtended, hasInfra := false, false
			for _, tag := range tags {
				name := strings.TrimPrefix(tag, "@")
				switch {
				case tag == "@extended":
					hasExtended = true
				case slices.Contains(infraTags, tag):
					hasInfra = true
				default:
					if _, ok := groups[name]; ok {
						subsys = append(subsys, tag)
					} else {
						t.Errorf("e2e/specs/%s: unknown tag %q", spec.Name(), tag)
					}
				}
			}
			if len(subsys) != 1 {
				t.Errorf("e2e/specs/%s: test must carry exactly one subsystem tag, got %v", spec.Name(), subsys)
			}
			if hasInfra && !hasExtended {
				t.Errorf("e2e/specs/%s: test with infra tag (%v) must also carry @extended", spec.Name(), tags)
			}
		}
	}
}

var (
	e2eTagArray = regexp.MustCompile(`tag\s*:\s*\[([^\]]*)\]`)
	e2eTagLit   = regexp.MustCompile(`['"](@[a-z0-9-]+)['"]`)
)

// parseE2ETestTags parses the options object of a Playwright test(title, { tag: [...] }, fn)
// call starting immediately after the opening '('.
func parseE2ETestTags(src string, start int) ([]string, bool) {
	i := skipJSExprToComma(src, start)
	if i < 0 {
		return nil, false
	}
	i = skipJSWS(src, i+1)
	if i >= len(src) || src[i] != '{' {
		return nil, false
	}
	end := matchJSBrace(src, i)
	if end < 0 {
		return nil, false
	}
	m := e2eTagArray.FindStringSubmatch(src[i : end+1])
	if m == nil {
		return nil, false
	}
	var tags []string
	for _, tm := range e2eTagLit.FindAllStringSubmatch(m[1], -1) {
		tags = append(tags, tm[1])
	}
	return tags, true
}

func skipJSWS(src string, i int) int {
	for i < len(src) {
		switch {
		case src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r':
			i++
		case i+1 < len(src) && src[i] == '/' && src[i+1] == '/':
			i += 2
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case i+1 < len(src) && src[i] == '/' && src[i+1] == '*':
			i += 2
			for i+1 < len(src) && (src[i] != '*' || src[i+1] != '/') {
				i++
			}
			if i+1 < len(src) {
				i += 2
			}
		default:
			return i
		}
	}
	return i
}

func skipJSString(src string, i int) int {
	quote := src[i]
	i++
	for i < len(src) {
		if src[i] == '\\' {
			i += 2
			continue
		}
		if src[i] == quote {
			return i + 1
		}
		i++
	}
	return i
}

// skipJSExprToComma advances from the first argument of a call to the top-level comma.
func skipJSExprToComma(src string, i int) int {
	depth := 0
	for i < len(src) {
		i = skipJSWS(src, i)
		if i >= len(src) {
			return -1
		}
		switch src[i] {
		case '\'', '"', '`':
			i = skipJSString(src, i)
		case '(', '[', '{':
			depth++
			i++
		case ')', ']', '}':
			if depth == 0 {
				return -1
			}
			depth--
			i++
		case ',':
			if depth == 0 {
				return i
			}
			i++
		default:
			i++
		}
	}
	return -1
}

// matchJSBrace returns the index of the '}' matching the '{' at start.
func matchJSBrace(src string, start int) int {
	depth := 0
	for i := start; i < len(src); {
		i = skipJSWS(src, i)
		if i >= len(src) {
			return -1
		}
		switch src[i] {
		case '\'', '"', '`':
			i = skipJSString(src, i)
		case '{':
			depth++
			i++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
			i++
		default:
			i++
		}
	}
	return -1
}

func TestParseE2ETestTags(t *testing.T) {
	longTitle := strings.Repeat("a", 600)
	cases := []struct {
		name string
		src  string
		want []string
		ok   bool
	}{
		{"single quotes", "test('hello', { tag: ['@core'] }, async () => {})", []string{"@core"}, true},
		{"double quotes and indented", "  test.skip(\"hello, world\", { tag: [\"@auth\", \"@extended\"] }, async () => {})", []string{"@auth", "@extended"}, true},
		{"long template title", "test(`" + longTitle + "`, { tag: ['@teams', '@extended'] }, async () => {})", []string{"@teams", "@extended"}, true},
		{"escaped quote in title", "test('it\\'s ok', { tag: ['@ops'] }, async () => {})", []string{"@ops"}, true},
		{"missing tags", "test('no tags', async () => {})", nil, false},
	}
	testCall := regexp.MustCompile(`(?m)^\s*test(?:\.(?:skip|fixme|only))?\s*\(`)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			loc := testCall.FindStringIndex(c.src)
			if loc == nil {
				t.Fatalf("did not match test call in %q", c.src)
			}
			got, ok := parseE2ETestTags(c.src, loc[1])
			if ok != c.ok || !slices.Equal(got, c.want) {
				t.Fatalf("got (%v, %v), want (%v, %v)", got, ok, c.want, c.ok)
			}
		})
	}
}
