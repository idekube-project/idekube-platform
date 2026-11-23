// Package archtest holds the code to the rules of AGENTS.md that no linter
// states: what a module may reach of another, and who writes a table.
//
// Where the code breaks a rule today, the break is listed as known; a test
// fails both on a new break and on a known one that is gone, so that the
// list only shrinks.
package archtest

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const module = "github.com/idekube-project/idekube-platform/backend/"

// root is the backend directory, which go test runs this package next to.
const root = ".."

// ratchet compares what the code does with what is known to break a rule.
func ratchet(t *testing.T, rule string, found, known []string) {
	t.Helper()
	slices.Sort(found)
	found = slices.Compact(found)
	for _, f := range found {
		if !slices.Contains(known, f) {
			t.Errorf("%s: %s", rule, f)
		}
	}
	for _, k := range known {
		if !slices.Contains(found, k) {
			t.Errorf("%s: %s no longer happens; take it off the known list", rule, k)
		}
	}
}

// owner is the module or plugin a path of the backend belongs to, e.g.
// modules/workspace; "" for what is neither.
func owner(path string) string {
	parts := strings.Split(filepath.ToSlash(path), "/")
	if len(parts) >= 2 && (parts[0] == "modules" || parts[0] == "plugins" || parts[0] == "core") {
		return parts[0] + "/" + parts[1]
	}
	return ""
}

// A module reads and writes another's tables through that module's services,
// not by importing its generated store.
func TestAModuleUsesNoOtherModulesStore(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "go", "list", "-f", `{{.ImportPath}} {{join .Imports " "}}`, "./...")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		own := owner(strings.TrimPrefix(fields[0], module))
		if !strings.HasPrefix(own, "modules/") && !strings.HasPrefix(own, "plugins/") {
			continue
		}
		for _, imported := range fields[1:] {
			store, ok := strings.CutSuffix(strings.TrimPrefix(imported, module), "/store")
			if ok && strings.HasPrefix(imported, module) && store != own {
				found = append(found, own+" -> "+store+"/store")
			}
		}
	}
	ratchet(t, "a module imports another's store", found, []string{
		"modules/auth -> modules/user/store",
		"modules/team -> modules/user/store",
		"plugins/canvas -> modules/user/store",
	})
}

// A plugin builds on the platform's modules, not on how a worker is told:
// the contract with workers changes with the platform, and what a plugin
// adds to a workspace it adds through workspace.Provisioning.
func TestAPluginKnowsNothingOfTheWorkerContract(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "go", "list", "-f", `{{.ImportPath}} {{join .Imports " "}}`, "./plugins/...")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		for _, imported := range fields[1:] {
			if path, ok := strings.CutPrefix(imported, module); ok && (path == "worker" || strings.HasPrefix(path, "worker/") || strings.HasPrefix(path, "gen/")) {
				found = append(found, owner(strings.TrimPrefix(fields[0], module))+" -> "+path)
			}
		}
	}
	ratchet(t, "a plugin imports the worker contract", found, nil)
}

var writes = regexp.MustCompile(`\b(?:INSERT INTO|UPDATE|DELETE FROM)\s+([a-z_]+)\b`)

// Every table has one writer: the module that owns it.
func TestEveryTableHasOneWriter(t *testing.T) {
	writers := map[string][]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if entry.IsDir() && (rel == "gen" || entry.Name() == "store") {
			return filepath.SkipDir
		}
		if entry.IsDir() || strings.HasSuffix(path, "_test.go") ||
			!strings.HasSuffix(path, ".go") && filepath.Base(path) != "queries.sql" {
			return nil
		}
		own := owner(rel)
		if own == "" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range writes.FindAllStringSubmatch(string(raw), -1) {
			if !slices.Contains(writers[m[1]], own) {
				writers[m[1]] = append(writers[m[1]], own)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for table, by := range writers {
		if len(by) > 1 {
			slices.Sort(by)
			found = append(found, table+": "+strings.Join(by, ", "))
		}
	}
	ratchet(t, "a table has more than one writer", found, []string{
		// The audit and job modules serve what core records and runs.
		"audit_logs: core/audit, modules/audit",
		"job_schedules: core/jobs, modules/job",
		"jobs: core/jobs, modules/job",
	})
}

// Modules and plugins stay importable by other distributions.
func TestNothingIsInternal(t *testing.T) {
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() && entry.Name() == "internal" {
			t.Errorf("%s: no internal/ in this module, see AGENTS.md", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The modules that have tables, in the order their migrations run: that of
// modules.Builtin. A module reads the schema of those before it.
var layers = []string{"worker", "user", "team", "template", "workspace", "variable", "storage", "notification", "network", "cluster", "observability", "backup"}

var block = regexp.MustCompile(`schema: \[([^\]]*)\]\n\s+queries: (\S+)`)

// A module's queries see only the tables of the server, its own and those of
// the modules below it, so that a query of a table above fails generation.
func TestAModuleReadsOnlyTheSchemaBelowIt(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(root, "sqlc.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	dirs, err := os.ReadDir(filepath.Join(root, "modules"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		if _, err := os.Stat(filepath.Join(root, "modules", dir.Name(), "migrations")); err == nil && !slices.Contains(layers, dir.Name()) {
			t.Errorf("modules/%s has migrations; give it its place in layers", dir.Name())
		}
	}
	var found []string
	for _, m := range block.FindAllStringSubmatch(string(raw), -1) {
		own := owner(m[2])
		at := len(layers)
		if name, ok := strings.CutPrefix(own, "modules/"); ok {
			at = slices.Index(layers, name)
		}
		for schema := range strings.SplitSeq(m[1], ",") {
			read, ok := strings.CutPrefix(strings.TrimSpace(schema), "modules/")
			read, _, _ = strings.Cut(read, "/")
			if ok && slices.Index(layers, read) > at {
				found = append(found, own+" -> modules/"+read)
			}
		}
	}
	ratchet(t, "a module reads the tables of a module above it", found, []string{
		// The user module shows each account's personal team.
		"modules/user -> modules/team",
	})
}
