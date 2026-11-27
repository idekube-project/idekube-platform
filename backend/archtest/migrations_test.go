package archtest

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// What a migration may not do while replicas of the previous release still
// run against the database, as they do during a rolling upgrade: remove or
// rename what they read, change its type, require what they do not write, or
// delete reference rows that old replicas still rely on.
var contracting = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bDROP\s+(COLUMN|TABLE)\b`),
	regexp.MustCompile(`(?i)\bRENAME\b`),
	regexp.MustCompile(`(?i)\bALTER\s+COLUMN\s+\S+\s+(SET\s+DATA\s+)?TYPE\b`),
	regexp.MustCompile(`(?i)\bSET\s+NOT\s+NULL\b`),
	regexp.MustCompile(`(?i)\bADD\s+COLUMN\s+[^;]*\bNOT\s+NULL\b`),
	regexp.MustCompile(`(?i)\bDELETE\s+FROM\b`),
	regexp.MustCompile(`(?i)\bTRUNCATE\b`),
}

var defaulted = regexp.MustCompile(`(?i)\bDEFAULT\b`)

// Pre-v0.1.0 historical DML contractions that already shipped before DELETE/TRUNCATE
// checks were added. Every new migration must annotate destructive DML with "-- contract:".
var legacyContractingDML = map[string]bool{
	"../modules/user/migrations/00005_template_reviewer.sql:10": true,
	"../plugins/canvas/migrations/00004_course_teams.sql:11":    true,
}

func checkMigrationContracts(file, sql string) []string {
	up, _, _ := strings.Cut(sql, "-- +goose Down")
	lines := strings.Split(up, "\n")
	var violations []string
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "--") {
			continue
		}
		for _, c := range contracting {
			if !c.MatchString(line) || c == contracting[4] && defaulted.MatchString(line) {
				continue
			}
			if i == 0 || !strings.Contains(lines[i-1], "-- contract:") {
				loc := fmt.Sprintf("%s:%d", filepath.ToSlash(file), i+1)
				if legacyContractingDML[loc] {
					continue
				}
				violations = append(violations, fmt.Sprintf("%s contracts the schema, which the previous release may still read: %s",
					loc, strings.TrimSpace(line)))
			}
		}
	}
	return violations
}

// Migrations only expand the schema, so that the previous release goes on
// working against it while a new one rolls out. A step that contracts it,
// once no release that needs what it removes runs any more, says so on the
// line before with "-- contract:" and why.
func TestMigrationsOnlyExpand(t *testing.T) {
	files, _ := filepath.Glob("../migrations/*.sql")
	for _, pattern := range []string{"../modules/*/migrations/*.sql", "../plugins/*/migrations/*.sql"} {
		more, _ := filepath.Glob(pattern)
		files = append(files, more...)
	}
	if len(files) == 0 {
		t.Fatal("no migrations found")
	}
	for _, file := range files {
		// A baseline creates what no earlier release had.
		if strings.HasPrefix(filepath.Base(file), "00001_") {
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range checkMigrationContracts(file, string(raw)) {
			t.Error(v)
		}
	}
}

func TestCheckMigrationContractsFlagsDestructiveDML(t *testing.T) {
	cases := []struct {
		name      string
		sql       string
		wantCount int
	}{
		{
			name:      "unannotated DELETE FROM fails",
			sql:       "-- +goose Up\nDELETE FROM roles WHERE name = 'old_role';\n",
			wantCount: 1,
		},
		{
			name:      "annotated DELETE FROM passes",
			sql:       "-- +goose Up\n-- contract: old_role removed in previous minor\nDELETE FROM roles WHERE name = 'old_role';\n",
			wantCount: 0,
		},
		{
			name:      "unannotated TRUNCATE fails",
			sql:       "-- +goose Up\nTRUNCATE roles;\n",
			wantCount: 1,
		},
		{
			name:      "DELETE FROM in Down section is ignored",
			sql:       "-- +goose Up\nALTER TABLE jobs ADD COLUMN priority smallint NOT NULL DEFAULT 0;\n-- +goose Down\nDELETE FROM roles WHERE name = 'new_role';\n",
			wantCount: 0,
		},
		{
			name:      "NOT NULL without DEFAULT fails",
			sql:       "-- +goose Up\nALTER TABLE jobs ADD COLUMN foo text NOT NULL;\n",
			wantCount: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := checkMigrationContracts("test/00002_example.sql", tc.sql)
			if len(got) != tc.wantCount {
				t.Fatalf("got %d violations (%v), want %d", len(got), got, tc.wantCount)
			}
		})
	}
}
