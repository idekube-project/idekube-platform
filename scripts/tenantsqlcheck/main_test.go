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
)

func TestTenantTablesFollowTheMigrations(t *testing.T) {
	tables, err := tenantTables(fixtureMigrations)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for name := range tables {
		got = append(got, name)
	}
	sort.Strings(got)
	want := []string{"Sprockets", "gadgets", "renamed_to", "widgets", "widgets_2026", "widgets_archive"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tenant tables = %v, want %v", got, want)
	}
}

// AC-NFR-ISO-001 / INV-TEN-008: tenant-table SQL outside db.Repository is rejected; scoped SQL and tests pass.
func TestCheckReportsUnscopedTenantSQL(t *testing.T) {
	var out bytes.Buffer
	count, err := check(fixtureMigrations, []string{fixtureSources}, &out)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		position, rest, _ := strings.Cut(line, ": ")
		table := strings.Split(rest, `"`)[1]
		file, lineCol, _ := strings.Cut(position, ":")
		lineNo, _, _ := strings.Cut(lineCol, ":")
		got = append(got, filepath.ToSlash(file)+":"+lineNo+" "+table)
	}
	want := []string{
		"bypass/bypass.go:10 widgets",
		"bypass/bypass.go:11 widgets",
		"bypass/bypass.go:12 Sprockets",
		"bypass/bypass.go:13 gadgets",
		"bypass/bypass.go:14 widgets_archive",
		"bypass/bypass.go:15 widgets_2026",
		"bypass/bypass.go:16 renamed_to",
		"bypass/bypass.go:17 widgets",
	}
	if !reflect.DeepEqual(got, want) || count != len(want) {
		t.Fatalf("violations (%d):\n%s\nwant:\n%s", count, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestRunExitCodes(t *testing.T) {
	tests := []struct {
		args []string
		want int
	}{
		{[]string{"-migrations", fixtureMigrations, fixtureSources}, 1},
		{[]string{"-migrations", fixtureMigrations, filepath.Join(fixtureSources, "repo")}, 0},
		{[]string{"-migrations", "testdata/missing", fixtureSources}, 1},
		{[]string{fixtureSources}, 2},
		{[]string{"-migrations", fixtureMigrations}, 2},
	}
	for _, tt := range tests {
		var stdout bytes.Buffer
		got, err := run(tt.args, &stdout)
		if got != tt.want || (err == nil) != (tt.want == 0) {
			t.Errorf("run(%v) = %d, %v; want %d\nstdout: %s", tt.args, got, err, tt.want, &stdout)
		}
	}
}
