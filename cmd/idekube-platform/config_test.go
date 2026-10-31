package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func execute(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	root := newRootCommand()
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(args)
	err = root.Execute()
	return out.String(), errOut.String(), err
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "idekube-platform.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

// AC-ADM-001: config validate exits non-zero with the path of every wrong value, honors env and --set, and resolves ${env:X}.
func TestConfigValidate(t *testing.T) {
	valid := writeConfig(t, "db:\n  dsn: ${env:CONFIG_TEST_DSN}\n  session:\n    statementTimeout: 30s\n"+keyProviderPlugin("/etc/idekube/kek/keys"))
	invalid := writeConfig(t, "db:\n  session:\n    statementTimeout: \"30\"\n  outbox:\n    batchSize: 0\n")
	tests := []struct {
		name       string
		args       []string
		env        map[string]string
		wantErr    bool
		wantStdout string
		wantStderr []string
	}{
		{name: "valid file", args: []string{"--config", valid}, env: map[string]string{"CONFIG_TEST_DSN": "postgres://db/idekube"}, wantStdout: "configuration is valid\n"},
		{
			name:       "defaults only lack the KeyProvider",
			args:       nil,
			wantErr:    true,
			wantStderr: []string{"PLUGIN_CARDINALITY_VIOLATION", "crypto.keyprovider.v1 accepts exactly one enabled plugin, 0 configured"},
		},
		{
			name:       "unresolved reference",
			args:       []string{"--config", valid},
			wantErr:    true,
			wantStderr: []string{"db.dsn: references environment variable CONFIG_TEST_DSN, which is not set"},
		},
		{
			name:    "every problem with path and hint",
			args:    []string{"--config", invalid},
			wantErr: true,
			wantStderr: []string{
				"invalid configuration (2 problems)",
				`db.session.statementTimeout: "30" is not a duration (use a Go duration such as`,
				"db.outbox.batchSize: 0 is below the minimum 1 (use a whole number of at least 1)",
			},
		},
		{
			name:       "environment overrides the file",
			args:       []string{"--config", valid},
			env:        map[string]string{"CONFIG_TEST_DSN": "postgres://db/idekube", "IDEKUBE_DB_SESSION_STATEMENT_TIMEOUT": "soon"},
			wantErr:    true,
			wantStderr: []string{`db.session.statementTimeout: "soon" is not a duration`},
		},
		{
			name:       "set overrides the environment",
			args:       []string{"--config", valid, "--set", "db.session.statementTimeout=45s"},
			env:        map[string]string{"CONFIG_TEST_DSN": "postgres://db/idekube", "IDEKUBE_DB_SESSION_STATEMENT_TIMEOUT": "soon"},
			wantStdout: "configuration is valid\n",
		},
		{
			name:       "unknown set key",
			args:       []string{"--set", "db.session.timeout=1s"},
			wantErr:    true,
			wantStderr: []string{"--set db.session.timeout: is not a configuration key"},
		},
		{
			name:       "missing file",
			args:       []string{"--config", filepath.Join(t.TempDir(), "absent.yaml")},
			wantErr:    true,
			wantStderr: []string{"read config file"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for name, value := range tt.env {
				t.Setenv(name, value)
			}
			stdout, stderr, err := execute(t, append([]string{"config", "validate"}, tt.args...)...)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v (stderr %q)", err, tt.wantErr, stderr)
			}
			if stdout != tt.wantStdout {
				t.Errorf("stdout = %q, want %q", stdout, tt.wantStdout)
			}
			for _, want := range tt.wantStderr {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr %q lacks %q", stderr, want)
				}
			}
		})
	}
}
