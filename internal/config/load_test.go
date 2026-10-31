package config

import (
	"errors"
	"io/fs"
	"maps"
	"strings"
	"testing"
	"time"
)

const configPath = "/etc/idekube/idekube-platform.yaml"

type fixture struct {
	file  string
	env   map[string]string
	files map[string]string
	sets  []string
}

func (f fixture) source() *Source {
	files := maps.Clone(f.files)
	if files == nil {
		files = map[string]string{}
	}
	source := &Source{
		Sets:      f.sets,
		LookupEnv: func(name string) (string, bool) { value, ok := f.env[name]; return value, ok },
		ReadFile: func(path string) ([]byte, error) {
			if content, ok := files[path]; ok {
				return []byte(content), nil
			}
			return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
		},
	}
	if f.file != "" {
		files[configPath] = f.file
		source.File = configPath
	}
	return source
}

func mustLoad(t *testing.T, f fixture) *PlatformConfig {
	t.Helper()
	config, err := Load(f.source())
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	return config
}

func mustProblems(t *testing.T, f fixture) []Problem {
	t.Helper()
	_, err := Load(f.source())
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("Load() error = %v, want *ValidationError", err)
	}
	return validationErr.Problems
}

func findProblem(t *testing.T, problems []Problem, path string) Problem {
	t.Helper()
	for _, problem := range problems {
		if problem.Path == path {
			return problem
		}
	}
	t.Fatalf("no problem at %s in %v", path, problems)
	return Problem{}
}

func TestPrecedenceFlagOverEnvOverFileOverDefault(t *testing.T) {
	defaultTimeout, err := time.ParseDuration(schemaAt(reflectSchema(), []string{"db", "session", "statementTimeout"}).Default.(string))
	if err != nil {
		t.Fatalf("schema default is not a duration: %v", err)
	}
	const (
		fileYAML = "db:\n  session:\n    statementTimeout: 41s\n  migration:\n    auto: false\n"
		envName  = "IDEKUBE_DB_SESSION_STATEMENT_TIMEOUT"
		autoEnv  = "IDEKUBE_DB_MIGRATION_AUTO"
	)
	tests := []struct {
		name             string
		file, env, set   bool
		wantTimeout      time.Duration
		wantAutoFromFile bool
	}{
		{name: "default only", wantTimeout: defaultTimeout},
		{name: "file over default", file: true, wantTimeout: 41 * time.Second, wantAutoFromFile: true},
		{name: "env over default", env: true, wantTimeout: 42 * time.Second},
		{name: "env over file", file: true, env: true, wantTimeout: 42 * time.Second},
		{name: "set over file", file: true, set: true, wantTimeout: 43 * time.Second, wantAutoFromFile: true},
		{name: "set over env", env: true, set: true, wantTimeout: 43 * time.Second},
		{name: "set over env over file", file: true, env: true, set: true, wantTimeout: 43 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := fixture{env: map[string]string{}}
			if tt.file {
				f.file = fileYAML
			}
			if tt.env {
				f.env[envName] = "42s"
			}
			if tt.set {
				f.sets = []string{"db.session.statementTimeout=43s"}
			}
			config := mustLoad(t, f)
			if got := config.DB.Session.StatementTimeout; got != tt.wantTimeout {
				t.Errorf("statementTimeout = %v, want %v", got, tt.wantTimeout)
			}
			if tt.wantAutoFromFile && config.DB.Migration.Auto {
				t.Error("file value auto: false was lost")
			}
		})
	}

	t.Run("each layer overrides a file boolean", func(t *testing.T) {
		config := mustLoad(t, fixture{file: fileYAML, env: map[string]string{autoEnv: "true"}})
		if !config.DB.Migration.Auto {
			t.Error("env true must override file false")
		}
		config = mustLoad(t, fixture{file: fileYAML, env: map[string]string{autoEnv: "true"}, sets: []string{"db.migration.auto=false"}})
		if config.DB.Migration.Auto {
			t.Error("--set false must override env true")
		}
	})
}

// AC-ADM-001: config validate reports the path of a wrong value; env overrides the file; ${env:X} resolves.
func TestACADM001(t *testing.T) {
	t.Run("wrong config reports path and fix", func(t *testing.T) {
		_, err := Load(fixture{file: "db:\n  session:\n    statementTimeout: \"30\"\n"}.source())
		if err == nil {
			t.Fatal("Load() accepted a duration without a unit")
		}
		want := `db.session.statementTimeout: "30" is not a duration (use a Go duration such as `
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q lacks %q", err, want)
		}
	})
	t.Run("env overrides file", func(t *testing.T) {
		config := mustLoad(t, fixture{
			file: "observability:\n  audit:\n    localFile:\n      dir: /from/file\n",
			env:  map[string]string{"IDEKUBE_OBSERVABILITY_AUDIT_LOCAL_FILE_DIR": "/from/env"},
		})
		if got := config.Observability.Audit.LocalFile.Dir; got != "/from/env" {
			t.Fatalf("dir = %q, want /from/env", got)
		}
	})
	t.Run("env reference resolves", func(t *testing.T) {
		config := mustLoad(t, fixture{
			file: "db:\n  dsn: ${env:TEST_DB_DSN}\n",
			env:  map[string]string{"TEST_DB_DSN": "postgres://idekube@db/idekube"},
		})
		if config.DB.DSN != "postgres://idekube@db/idekube" {
			t.Fatalf("dsn = %q", config.DB.DSN)
		}
	})
	t.Run("file reference resolves without trailing newline", func(t *testing.T) {
		config := mustLoad(t, fixture{
			file:  "db:\n  listenDsn: ${file:/run/secrets/listen-dsn}\n",
			files: map[string]string{"/run/secrets/listen-dsn": "postgres://direct/idekube\n"},
		})
		if config.DB.ListenDSN != "postgres://direct/idekube" {
			t.Fatalf("listenDsn = %q", config.DB.ListenDSN)
		}
	})
	t.Run("references inside environment values and plugin config resolve", func(t *testing.T) {
		config := mustLoad(t, fixture{
			file:  "plugins:\n  - {name: smtp, extensionPoint: notify.channel.v1, mode: builtin, config: {password: \"${env:SMTP_PASSWORD}\"}}\n",
			env:   map[string]string{"IDEKUBE_DB_DSN": "${file:/run/secrets/dsn}", "SMTP_PASSWORD": "pw"},
			files: map[string]string{"/run/secrets/dsn": "postgres://from-file"},
		})
		if config.DB.DSN != "postgres://from-file" || config.Plugins[0].Config["password"] != "pw" {
			t.Fatalf("dsn = %q, plugin config = %v", config.DB.DSN, config.Plugins[0].Config)
		}
	})
}

func TestUnknownKeysAreRejected(t *testing.T) {
	tests := []struct {
		name, file, path, hint string
	}{
		{name: "top level", file: "serverr:\n  listen: \":1\"\n", path: "serverr", hint: `"server"`},
		{name: "nested wrong case", file: "db:\n  session:\n    statementtimeout: 5s\n", path: "db.session.statementtimeout", hint: `"statementTimeout"`},
		{name: "no close match lists allowed keys", file: "db:\n  migration:\n    zzzzzz: 1\n", path: "db.migration.zzzzzz", hint: "statementTimeout, auto"},
		{name: "inside a plugin entry", file: "plugins:\n  - {name: a, extensionPoint: p, mode: builtin, endpoint: x}\n", path: "plugins[0].endpoint", hint: "allowed keys"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problem := findProblem(t, mustProblems(t, fixture{file: tt.file}), tt.path)
			if problem.Message != "unknown key" || !strings.Contains(problem.Hint, tt.hint) {
				t.Fatalf("problem = %+v, want unknown key with hint containing %s", problem, tt.hint)
			}
		})
	}
	t.Run("decoder rejects keys the schema missed", func(t *testing.T) {
		if _, err := decode(map[string]any{"server": map[string]any{"listen": ":1", "bogus": true}}); err == nil {
			t.Fatal("decode() accepted an unknown key")
		}
	})
}

func TestValuesAreValidatedWithRepairHints(t *testing.T) {
	plugin := func(fields string) string {
		return "plugins:\n  - {" + fields + "}\n"
	}
	tests := []struct {
		name, file, path, message, hint string
	}{
		{"duration as number", "db:\n  session:\n    lockTimeout: 30\n", "db.session.lockTimeout", "expected a duration string", "Go duration"},
		{"duration without unit", "db:\n  session:\n    lockTimeout: \"30\"\n", "db.session.lockTimeout", `"30" is not a duration`, "Go duration"},
		{"negative duration", "db:\n  outbox:\n    retentionFloor: -1m\n", "db.outbox.retentionFloor", "negative duration", "Go duration"},
		{"byte size with decimal unit", "observability:\n  audit:\n    localFile:\n      maxFileSize: 100MB\n", "observability.audit.localFile.maxFileSize", `"100MB" is not a byte size`, "MiB"},
		{"byte size as number", "observability:\n  audit:\n    localFile:\n      maxTotalSize: 1024\n", "observability.audit.localFile.maxTotalSize", "expected a byte size string", "GiB"},
		{"enum", "observability:\n  logging:\n    level: verbose\n", "observability.logging.level", `"verbose" is not an allowed value`, "debug, info, warn, error"},
		{"minimum", "db:\n  outbox:\n    batchSize: 0\n", "db.outbox.batchSize", "below the minimum 1", "at least 1"},
		{"maximum", "observability:\n  tracing:\n    sampleRatio: 1.5\n", "observability.tracing.sampleRatio", "above the maximum 1", "between 0 and 1"},
		{"boolean", "db:\n  migration:\n    auto: \"yes\"\n", "db.migration.auto", "expected a boolean", "true or false"},
		{"string read as number", "server:\n  listen: 8080\n", "server.listen", "expected a string", "quote"},
		{"empty section", "db:\n", "db", "expected a mapping, got null", "remove the key"},
		{"yaml timestamp", "observability:\n  audit:\n    localFile:\n      dir: 2026-10-31\n", "observability.audit.localFile.dir", "YAML timestamp", "quote"},
		{"plugin mode", plugin("name: a, extensionPoint: p, mode: remote"), "plugins[0].mode", `"remote" is not an allowed value`, "builtin, external"},
		{"plugin name missing", plugin("extensionPoint: p, mode: builtin"), "plugins[0].name", "is required", "add it"},
		{"plugin mode missing", plugin("name: a, extensionPoint: p"), "plugins[0].mode", "is required", "builtin, external"},
		{"external without target", plugin("name: a, extensionPoint: p, mode: external"), "plugins[0].external", "exactly one of command or endpoint", "external.endpoint"},
		{"external with both targets", plugin("name: a, extensionPoint: p, mode: external, external: {command: [x], endpoint: 'h:1'}"), "plugins[0].external", "exactly one of command or endpoint", "external.command"},
		{"builtin with external block", plugin("name: a, extensionPoint: p, mode: builtin, external: {endpoint: 'h:1'}"), "plugins[0].external", "only valid with mode external", "remove it"},
		{"plugin timeout", plugin("name: a, extensionPoint: p, mode: builtin, timeout: soon"), "plugins[0].timeout", `"soon" is not a duration`, "Go duration"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problem := findProblem(t, mustProblems(t, fixture{file: tt.file}), tt.path)
			if !strings.Contains(problem.Message, tt.message) || !strings.Contains(problem.Hint, tt.hint) {
				t.Fatalf("problem = %q, want message containing %q and hint containing %q", problem, tt.message, tt.hint)
			}
		})
	}
}

func TestEveryProblemIsReported(t *testing.T) {
	problems := mustProblems(t, fixture{
		file: "db:\n  session:\n    lockTimeout: x\n  bogus: 1\nobservability:\n  logging:\n    level: loud\n" +
			"plugins:\n  - {name: a, extensionPoint: p, mode: builtin}\n  - {name: b, extensionPoint: p, mode: nope}\n",
		env:  map[string]string{"IDEKUBE_DB_OUTBOX_BATCH_SIZE": "many"},
		sets: []string{"db.migration.auto=perhaps"},
	})
	for _, path := range []string{"db.session.lockTimeout", "db.bogus", "observability.logging.level", "plugins[1].mode", "db.outbox.batchSize", "db.migration.auto"} {
		findProblem(t, problems, path)
	}
	if len(problems) != 6 {
		t.Errorf("got %d problems, want 6: %v", len(problems), problems)
	}
}

func TestEnvironmentAndSetValues(t *testing.T) {
	t.Run("parsed by key type", func(t *testing.T) {
		config := mustLoad(t, fixture{
			env:  map[string]string{"IDEKUBE_OBSERVABILITY_TRACING_SAMPLE_RATIO": "0.25", "IDEKUBE_DB_OUTBOX_BATCH_SIZE": "7"},
			sets: []string{"observability.metrics.highCardinalityLabels=true", "db.dsn=postgres://u:p@h/db?a=b,c", "observability.audit.localFile.maxFileSize=3MiB"},
		})
		if config.Observability.Tracing.SampleRatio != 0.25 || config.DB.Outbox.BatchSize != 7 || !config.Observability.Metrics.HighCardinalityLabels {
			t.Errorf("typed overrides not applied: %+v", config.Observability)
		}
		if config.DB.DSN != "postgres://u:p@h/db?a=b,c" || config.Observability.Audit.LocalFile.MaxFileSize != 3<<20 {
			t.Errorf("dsn = %q, maxFileSize = %d", config.DB.DSN, config.Observability.Audit.LocalFile.MaxFileSize)
		}
	})

	tests := []struct {
		name          string
		env           map[string]string
		sets          []string
		path, message string
		hint          string
	}{
		{name: "env not a boolean", env: map[string]string{"IDEKUBE_DB_MIGRATION_AUTO": "maybe"}, path: "db.migration.auto", message: "IDEKUBE_DB_MIGRATION_AUTO gives \"maybe\", which is not a boolean", hint: "true or false"},
		{name: "env not an integer", env: map[string]string{"IDEKUBE_DB_OUTBOX_CLEANUP_BATCH_SIZE": "1e3"}, path: "db.outbox.cleanupBatchSize", message: "not an integer", hint: "whole number"},
		{name: "set not a number", sets: []string{"observability.tracing.sampleRatio=half"}, path: "observability.tracing.sampleRatio", message: "--set gives \"half\"", hint: "between 0 and 1"},
		{name: "set without equals", sets: []string{"db.dsn"}, path: "--set", message: "argument 1 is not of the form key=value", hint: "--set db."},
		{name: "set unknown key", sets: []string{"db.sesion.lockTimeout=1s"}, path: "--set db.sesion.lockTimeout", message: "is not a configuration key", hint: `"db.session.lockTimeout"`},
		{name: "set section", sets: []string{"db.session=1s"}, path: "--set db.session", message: "is a section", hint: "statementTimeout"},
		{name: "set list entry", sets: []string{"plugins[0].enabled=false"}, path: "--set plugins[0].enabled", message: "cannot be set with --set", hint: "config file"},
		{name: "set into free-form plugin config", sets: []string{"plugins.config.x=1"}, path: "--set plugins.config.x", message: "cannot be set with --set", hint: "config file"},
		{name: "set value checked by schema", sets: []string{"db.session.lockTimeout=10"}, path: "db.session.lockTimeout", message: `"10" is not a duration`, hint: "Go duration"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problem := findProblem(t, mustProblems(t, fixture{env: tt.env, sets: tt.sets}), tt.path)
			if !strings.Contains(problem.Message, tt.message) || !strings.Contains(problem.Hint, tt.hint) {
				t.Fatalf("problem = %q, want message containing %q and hint containing %q", problem, tt.message, tt.hint)
			}
		})
	}
}

func TestReferenceProblemsNameThePath(t *testing.T) {
	tests := []struct {
		name, file, path, message string
	}{
		{"missing variable", "db:\n  dsn: ${env:MISSING_DSN}\n", "db.dsn", "MISSING_DSN, which is not set"},
		{"empty variable name", "db:\n  dsn: ${env:}\n", "db.dsn", "empty environment variable name"},
		{"unreadable file", "db:\n  dsn: ${file:/run/secrets/absent}\n", "db.dsn", "cannot be read"},
		{"relative file", "db:\n  dsn: ${file:secrets/dsn}\n", "db.dsn", "relative path"},
		{"embedded reference", "db:\n  dsn: postgres://u:${env:PW}@h/db\n", "db.dsn", "inside a longer value"},
		{"inside a list", "plugins:\n  - {name: a, extensionPoint: p, mode: external, external: {command: [\"${env:NOPE}\"]}}\n", "plugins[0].external.command[0]", "NOPE, which is not set"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problems := mustProblems(t, fixture{file: tt.file})
			problem := findProblem(t, problems, tt.path)
			if !strings.Contains(problem.Message, tt.message) {
				t.Fatalf("problem = %q, want message containing %q", problem, tt.message)
			}
			if len(problems) != 1 {
				t.Errorf("an unresolved reference must be reported once, got %v", problems)
			}
		})
	}
}

func TestSecretValuesNeverAppearInErrors(t *testing.T) {
	const secret = "s3cr3t-Sentinel-Value"
	secretFile := map[string]string{"/run/secrets/value": secret + "\n"}
	brokenElsewhere := "observability:\n  logging:\n    level: loud\n"
	tests := []struct {
		name, file, path string
		env              map[string]string
		sets             []string
	}{
		{name: "env reference into a duration", file: "db:\n  session:\n    lockTimeout: ${env:SECRET}\n", path: "db.session.lockTimeout"},
		{name: "file reference into a duration", file: "db:\n  session:\n    lockTimeout: ${file:/run/secrets/value}\n", path: "db.session.lockTimeout"},
		{name: "env reference into an enum", file: "observability:\n  logging:\n    format: ${env:SECRET}\n", path: "observability.logging.format"},
		{name: "env reference into a number", file: "db:\n  outbox:\n    batchSize: ${env:SECRET}\n", path: "db.outbox.batchSize"},
		{name: "secret key set by environment", file: brokenElsewhere, env: map[string]string{"IDEKUBE_DB_DSN": secret}, path: "observability.logging.level"},
		{name: "secret key set by flag", file: brokenElsewhere, sets: []string{"db.listenDsn=" + secret}, path: "observability.logging.level"},
		{name: "secret in plugin config", file: brokenElsewhere + "plugins:\n  - {name: a, extensionPoint: p, mode: builtin, config: {password: \"${env:SECRET}\"}}\n", path: "observability.logging.level"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"SECRET": secret}
			maps.Copy(env, tt.env)
			_, err := Load(fixture{file: tt.file, env: env, files: secretFile, sets: tt.sets}.source())
			if err == nil {
				t.Fatal("Load() accepted an invalid configuration")
			}
			if !strings.Contains(err.Error(), tt.path+":") {
				t.Errorf("error %q does not name %s", err, tt.path)
			}
			if strings.Contains(err.Error(), "s3cr3t") {
				t.Fatalf("error leaks the secret value: %q", err)
			}
		})
	}
}

func TestPluginEntries(t *testing.T) {
	config := mustLoad(t, fixture{file: `plugins:
  - name: kubernetes
    extensionPoint: runtime.provider.v1
    mode: builtin
    required: true
    config: {leaderElection: {leaseDuration: 15s}}
  - name: ldap-corp
    type: ldap
    extensionPoint: identity.provider.v1
    mode: external
    enabled: false
    timeout: 15s
    external:
      endpoint: idekube-plugin-identity-ldap.idekube.svc:9500
      tls: {caFile: /etc/ca.crt}
      startupTimeout: 30s
`})
	if len(config.Plugins) != 2 {
		t.Fatalf("got %d plugins, want 2", len(config.Plugins))
	}
	kubernetes, ldap := config.Plugins[0], config.Plugins[1]
	if !kubernetes.Enabled || kubernetes.Type != "kubernetes" || !kubernetes.Required || kubernetes.Mode != PluginModeBuiltin {
		t.Errorf("kubernetes entry = %+v, want enabled by default and type defaulted to name", kubernetes)
	}
	election, ok := kubernetes.Config["leaderElection"].(map[string]any)
	if !ok || election["leaseDuration"] != "15s" {
		t.Errorf("plugin config keys must keep their case: %v", kubernetes.Config)
	}
	if ldap.Enabled || ldap.Type != "ldap" || ldap.Timeout != 15*time.Second || ldap.External.StartupTimeout != 30*time.Second {
		t.Errorf("ldap entry = %+v", ldap)
	}
	if ldap.External.Endpoint == "" || ldap.External.TLS.CAFile != "/etc/ca.crt" {
		t.Errorf("ldap external = %+v", ldap.External)
	}
}

func TestLoadFailures(t *testing.T) {
	if _, err := Load(&Source{}); err == nil {
		t.Error("Load() accepted a source without LookupEnv and ReadFile")
	}
	missing := fixture{}.source()
	missing.File = "/nonexistent/idekube-platform.yaml"
	if _, err := Load(missing); err == nil || !strings.Contains(err.Error(), missing.File) {
		t.Errorf("missing file error = %v, want it to name the file", err)
	}
	for _, content := range []string{"db: [unclosed\n", "- a list\n- not a mapping\n"} {
		_, err := Load(fixture{file: content}.source())
		var validationErr *ValidationError
		if err == nil || errors.As(err, &validationErr) {
			t.Errorf("Load(%q) error = %v, want a parse error", content, err)
		}
	}
}
