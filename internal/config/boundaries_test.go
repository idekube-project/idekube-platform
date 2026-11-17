package config

import (
	"strings"
	"testing"
)

// AC-ADM-001: the effective configuration follows flag > environment > file.
func TestFlagOverridesAnInvalidEnvironmentValue(t *testing.T) {
	config := mustLoad(t, fixture{
		env:  map[string]string{"IDEKUBE_DB_MIGRATION_AUTO": "invalid"},
		sets: []string{"db.migration.auto=false"},
	})
	if config.DB.Migration.Auto {
		t.Fatal("flag value was not applied")
	}
}

// AC-ADM-001: YAML validation applies to the merged value without hiding invalid sections or unknown keys.
func TestOverridesReplaceTimestampLeaves(t *testing.T) {
	const file = "observability:\n  logging:\n    level: 2026-01-01\n"
	for _, test := range []struct {
		name string
		f    fixture
	}{
		{"environment", fixture{file: file, env: map[string]string{"IDEKUBE_OBSERVABILITY_LOGGING_LEVEL": "info"}}},
		{"flag", fixture{file: file, sets: []string{"observability.logging.level=info"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := mustLoad(t, test.f).Observability.Logging.Level; got != "info" {
				t.Fatalf("logging.level = %s, want the overriding value", got)
			}
		})
	}
	problem := findProblem(t, mustProblems(t, fixture{file: file}), "observability.logging.level")
	if !strings.Contains(problem.Message, "YAML timestamp") {
		t.Fatalf("unoverridden timestamp = %v, want an explicit timestamp diagnostic", problem)
	}
	for _, test := range []struct {
		name, file, path, message string
	}{
		{"section", "observability: invalid\n", "observability", "expected a mapping"},
		{"unknown key", "observability:\n  logging:\n    levele: info\n", "observability.logging.levele", "unknown key"},
	} {
		t.Run(test.name, func(t *testing.T) {
			problems := mustProblems(t, fixture{file: test.file, sets: []string{"observability.logging.level=info"}})
			if problem := findProblem(t, problems, test.path); !strings.Contains(problem.Message, test.message) {
				t.Fatalf("invalid file structure = %v, want %s", problem, test.message)
			}
		})
	}
}
