package main

import (
	"bytes"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

const (
	fixtureMigrations = "testdata/migrations"
	fixtureSources    = "testdata/src"
	fixtureDBDir      = "testdata/src/dbpkg"
)

func sortedNames(set map[string]bool) []string {
	var names []string
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func TestSchemaFollowsTheMigrations(t *testing.T) {
	tables, err := loadSchema(fixtureMigrations)
	if err != nil {
		t.Fatal(err)
	}
	wantTenant := []string{"Sprockets", "gadgets", "renamed_to", "widgets", "widgets_2026", "widgets_archive"}
	if got := sortedNames(tables.tenantTables()); !reflect.DeepEqual(got, wantTenant) {
		t.Fatalf("tenant tables = %v, want %v", got, wantTenant)
	}
	if got := sortedNames(tables.ownedBy(dbModule)); !reflect.DeepEqual(got, []string{"leases", "outbox", "shard_leases"}) {
		t.Fatalf("db tables = %v", got)
	}
	if owner := tables["renamed_to"].owner; owner != "fixture" {
		t.Fatalf("renamed table owner = %q, want the module that created it", owner)
	}
}

// AC-NFR-ISO-001 / INV-TEN-008: tenant-table SQL outside db.Repository is rejected unless it only inserts rows; db SQL
// names only db tables; no SQL outside db names the lease tables. Scoped SQL, prose, and tests pass.
func TestCheckReportsViolations(t *testing.T) {
	var out bytes.Buffer
	count, err := check(fixtureMigrations, fixtureDBDir, []string{"leases", "shard_leases"}, []string{fixtureSources}, &out)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		position, rest, _ := strings.Cut(line, ": ")
		ruleName := strings.TrimPrefix(strings.Split(rest, "]")[0], "[")
		table := strings.Split(rest, `"`)[1]
		file, lineCol, _ := strings.Cut(position, ":")
		lineNo, _, _ := strings.Cut(lineCol, ":")
		got = append(got, filepath.ToSlash(file)+":"+lineNo+" "+ruleName+" "+table)
	}
	want := []string{
		"bypass/bypass.go:10 tenant-scope widgets",
		"bypass/bypass.go:11 tenant-scope widgets",
		"bypass/bypass.go:12 tenant-scope Sprockets",
		"bypass/bypass.go:13 tenant-scope gadgets",
		"bypass/bypass.go:14 tenant-scope widgets_archive",
		"bypass/bypass.go:15 tenant-scope widgets_2026",
		"bypass/bypass.go:16 tenant-scope renamed_to",
		"bypass/bypass.go:17 tenant-scope widgets",
		"dbpkg/db.go:17 db-own-tables settings",
		"dbpkg/db.go:18 db-own-tables gizmos",
		"dbpkg/db.go:19 db-own-tables scratch",
		"dbpkg/db.go:20 db-own-tables settings",
		"dbpkg/db.go:21 db-own-tables gizmos",
		"leasebypass/lease.go:5 db-private-tables shard_leases",
		"leasebypass/lease.go:6 db-private-tables leases",
	}
	if !reflect.DeepEqual(got, want) || count != len(want) {
		t.Fatalf("violations (%d):\n%s\nwant:\n%s", count, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestRunExitCodes(t *testing.T) {
	base := []string{"-migrations", fixtureMigrations, "-db-dir", fixtureDBDir, "-db-private-tables", "leases,shard_leases"}
	with := func(extra ...string) []string { return append(append([]string(nil), base...), extra...) }
	tests := []struct {
		args []string
		want int
	}{
		{with(fixtureSources), 1},
		{with(filepath.Join(fixtureSources, "repo")), 0},
		{with(filepath.Join(fixtureSources, "dbpkg")), 1},
		{with(filepath.Join(fixtureSources, "leasebypass")), 1},
		{[]string{"-migrations", fixtureMigrations, "-db-dir", fixtureDBDir, filepath.Join(fixtureSources, "leasebypass")}, 0},
		{[]string{"-migrations", fixtureMigrations, "-db-dir", fixtureDBDir, "-db-private-tables", "widgets", fixtureSources}, 1},
		{[]string{"-migrations", "testdata/missing", "-db-dir", fixtureDBDir, fixtureSources}, 1},
		{[]string{"-migrations", fixtureMigrations, fixtureSources}, 2},
		{[]string{"-db-dir", fixtureDBDir, fixtureSources}, 2},
		{[]string{"-migrations", fixtureMigrations, "-db-dir", fixtureDBDir}, 2},
	}
	for _, tt := range tests {
		var stdout bytes.Buffer
		got, err := run(tt.args, &stdout)
		if got != tt.want || (err == nil) != (tt.want == 0) {
			t.Errorf("run(%v) = %d, %v; want %d\nstdout: %s", tt.args, got, err, tt.want, &stdout)
		}
	}
}
