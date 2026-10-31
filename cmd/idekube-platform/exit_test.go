package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func keyProviderPlugin(keyFile string) string {
	return fmt.Sprintf("plugins:\n  - {name: file, extensionPoint: crypto.keyprovider.v1, mode: builtin, required: true, config: {keyFile: %q}}\n", keyFile)
}

// failingStart runs command on ephemeral ports against an unreachable database, so a process that gets past its
// plugins fails at the database.
func failingStart(t *testing.T, yaml string, command ...string) (string, error) {
	t.Helper()
	args := append(command, "--config", writeConfig(t, yaml),
		"--set", "server.listen=127.0.0.1:0", "--set", "observability.metrics.listen=127.0.0.1:0",
		"--set", "db.dsn=postgres://nobody@127.0.0.1:1/none?connect_timeout=1", "--set", "observability.audit.localFile.dir="+t.TempDir())
	_, stderr, err := execute(t, args...)
	return stderr, err
}

// AC-PLG-004, AC-PLG-007: a plugin failure stops every process command, and config validate where it can be found
// offline, with exit code 3, the plugins[i].config.<path> of the problem, and its PLUGIN_* reason.
func TestPluginFailuresExitWithCode3(t *testing.T) {
	missingKeyFile := filepath.Join(t.TempDir(), "absent", "keys")
	keyFile := writeKeyFile(t)
	tests := []struct {
		name string
		yaml string
		// offline means config validate finds it too; a constructor failure shows only at startup.
		offline bool
		want    []string
	}{
		{"no KeyProvider", "", true, []string{"PLUGIN_CARDINALITY_VIOLATION", "crypto.keyprovider.v1 accepts exactly one enabled plugin, 0 configured"}},
		{
			"required plugin setting missing",
			"plugins:\n  - {name: file, extensionPoint: crypto.keyprovider.v1, mode: builtin, required: true}\n",
			true,
			[]string{"PLUGIN_CONFIG_INVALID", "plugins[0].config.keyFile: required"},
		},
		{
			"unregistered builtin",
			"plugins:\n  - {name: vault, extensionPoint: crypto.keyprovider.v1, mode: builtin, required: true}\n",
			true,
			[]string{"PLUGIN_NOT_REGISTERED", `plugins[0].name: "vault"`},
		},
		{
			"audit sink setting",
			keyProviderPlugin(keyFile) + "observability:\n  audit:\n    sinks:\n      - {name: out, type: stdout, config: {format: xml}}\n",
			true,
			[]string{"PLUGIN_CONFIG_INVALID", "observability.audit.sinks[0].config.format: unknown key"},
		},
		{"required plugin cannot start", keyProviderPlugin(missingKeyFile), false, []string{"PLUGIN_UNAVAILABLE", "plugins[0] (file)", "open key file"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commands := [][]string{{"server"}, {"controller"}, {"all-in-one"}, {"config", "validate"}}
			for _, command := range commands {
				stderr, err := failingStart(t, tt.yaml, command...)
				if command[0] == "config" && !tt.offline {
					if err != nil {
						t.Errorf("config validate = %v, want success: the problem shows only when the plugin starts", err)
					}
					continue
				}
				if command[0] == "server" && strings.Contains(tt.name, "audit sink") {
					if err == nil || exitCode(err) == exitPluginFailure {
						t.Errorf("server = %v (exit %d), want it to ignore the audit sinks it does not host", err, exitCode(err))
					}
					continue
				}
				if code := exitCode(err); code != exitPluginFailure {
					t.Errorf("%v: exit code %d (%v), want %d", command, code, err, exitPluginFailure)
				}
				for _, want := range tt.want {
					if !strings.Contains(stderr, want) {
						t.Errorf("%v: stderr %q lacks %q", command, stderr, want)
					}
				}
			}
		})
	}
}

func TestInvalidConfigurationExitsWithCode2(t *testing.T) {
	yaml := "server:\n  shutdownTimeout: soon\n" + keyProviderPlugin("/etc/idekube/kek/keys")
	for _, command := range [][]string{{"all-in-one"}, {"config", "validate"}} {
		stderr, err := failingStart(t, yaml, command...)
		if code := exitCode(err); code != exitInvalidConfig {
			t.Errorf("%v: exit code %d (%v), want %d", command, code, err, exitInvalidConfig)
		}
		if !strings.Contains(stderr, `server.shutdownTimeout: "soon" is not a duration (use a Go duration such as 30s)`) {
			t.Errorf("%v: stderr %q lacks the path, problem, and hint", command, stderr)
		}
	}
}

func TestExitCodeOfOtherFailuresIs1(t *testing.T) {
	stderr, err := failingStart(t, keyProviderPlugin(writeKeyFile(t)), "server")
	if code := exitCode(err); code != exitFailure || !strings.Contains(stderr, "the database is unreachable at startup") {
		t.Fatalf("server with an unreachable database: exit code %d, stderr %q; want %d naming the database", code, stderr, exitFailure)
	}
	if exitCode(nil) != 0 {
		t.Fatal("exitCode(nil) != 0")
	}
}
