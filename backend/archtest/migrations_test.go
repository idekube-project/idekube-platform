package archtest

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// What a migration may not do while replicas of the previous release still
// run against the database, as they do during a rolling upgrade: remove or
// rename what they read, change its type, or require what they do not write.
var contracting = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bDROP\s+(COLUMN|TABLE)\b`),
	regexp.MustCompile(`(?i)\bRENAME\b`),
	regexp.MustCompile(`(?i)\bALTER\s+COLUMN\s+\S+\s+(SET\s+DATA\s+)?TYPE\b`),
	regexp.MustCompile(`(?i)\bSET\s+NOT\s+NULL\b`),
	regexp.MustCompile(`(?i)\bADD\s+COLUMN\s+[^;]*\bNOT\s+NULL\b`),
}

var defaulted = regexp.MustCompile(`(?i)\bDEFAULT\b`)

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
		up, _, _ := strings.Cut(string(raw), "-- +goose Down")
		lines := strings.Split(up, "\n")
		for i, line := range lines {
			if strings.HasPrefix(strings.TrimSpace(line), "--") {
				continue
			}
			for _, c := range contracting {
				if !c.MatchString(line) || c == contracting[4] && defaulted.MatchString(line) {
					continue
				}
				if i == 0 || !strings.Contains(lines[i-1], "-- contract:") {
					t.Errorf("%s:%d contracts the schema, which the previous release may still read: %s",
						file, i+1, strings.TrimSpace(line))
				}
			}
		}
	}
}
