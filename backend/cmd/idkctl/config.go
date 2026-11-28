package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"sigs.k8s.io/yaml"

	"github.com/idekube-project/idekube-platform/backend/client"
	"github.com/idekube-project/idekube-platform/backend/core/config"
)

// ContextConfig stores connection details for one IDEKube installation.
type ContextConfig struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	Team  string `json:"team,omitempty"`
}

// FileConfig is persisted in ~/.config/idekube/config.json.
type FileConfig struct {
	CurrentContext string                   `json:"current_context"`
	Contexts       map[string]ContextConfig `json:"contexts"`
}

type cliEnv struct {
	configPath     string
	configExplicit bool
	urlFlag        string
	tokenFlag      string
	contextFlag    string
	teamFlag       string
	output         string
	quiet          bool
	stdin          io.Reader
	stdout         io.Writer
	stderr         io.Writer
}

func defaultConfigPath() string {
	if p := os.Getenv("IDEKUBE_CONFIG"); p != "" {
		return p
	}
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "idekube", "config.json")
}

func parseGlobalFlags(args []string, stdin io.Reader, stdout, stderr io.Writer) (*cliEnv, []string, error) {
	env := &cliEnv{
		configPath:     defaultConfigPath(),
		configExplicit: os.Getenv("IDEKUBE_CONFIG") != "",
		output:         "table",
		stdin:          stdin,
		stdout:         stdout,
		stderr:         stderr,
	}
	var rest []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		// Everything after "--" belongs verbatim to the subcommand (e.g. idkctl ssh box -- ls -la).
		if arg == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		takeVal := func() (string, error) {
			if k, v, ok := strings.Cut(arg, "="); ok {
				_ = k
				return v, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("flag %s requires a value", arg)
			}
			i++
			return args[i], nil
		}
		switch {
		case arg == "--config" || strings.HasPrefix(arg, "--config="):
			v, err := takeVal()
			if err != nil {
				return nil, nil, err
			}
			env.configPath = v
			env.configExplicit = true
		case arg == "--url" || strings.HasPrefix(arg, "--url="):
			v, err := takeVal()
			if err != nil {
				return nil, nil, err
			}
			env.urlFlag = v
		case arg == "--token" || strings.HasPrefix(arg, "--token="):
			v, err := takeVal()
			if err != nil {
				return nil, nil, err
			}
			env.tokenFlag = v
		case arg == "--context" || strings.HasPrefix(arg, "--context="):
			v, err := takeVal()
			if err != nil {
				return nil, nil, err
			}
			env.contextFlag = v
		case arg == "-t" || arg == "--team" || strings.HasPrefix(arg, "--team="):
			v, err := takeVal()
			if err != nil {
				return nil, nil, err
			}
			env.teamFlag = v
		case arg == "-o" || arg == "--output" || strings.HasPrefix(arg, "--output="):
			v, err := takeVal()
			if err != nil {
				return nil, nil, err
			}
			if v != "table" && v != "json" && v != "yaml" {
				return nil, nil, fmt.Errorf("unsupported output format %q (want table, json or yaml)", v)
			}
			env.output = v
		case arg == "-q" || arg == "--quiet":
			env.quiet = true
		default:
			rest = append(rest, arg)
		}
	}
	return env, rest, nil
}

func (e *cliEnv) loadConfig() (FileConfig, error) {
	cfg := FileConfig{Contexts: map[string]ContextConfig{}}
	raw, err := os.ReadFile(e.configPath)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("reading %s: %w", e.configPath, err)
	}
	if cfg.Contexts == nil {
		cfg.Contexts = map[string]ContextConfig{}
	}
	return cfg, nil
}

func (e *cliEnv) writeConfigUnlocked(cfg FileConfig) error {
	dir := filepath.Dir(e.configPath)
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmpFile, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	defer func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if _, err := tmpFile.Write(raw); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, e.configPath); err != nil {
		return err
	}
	tmpPath = ""
	return nil
}

func (e *cliEnv) saveConfig(cfg FileConfig) error {
	if err := os.MkdirAll(filepath.Dir(e.configPath), 0o700); err != nil {
		return err
	}
	unlock, err := lockConfigFile(e.configPath + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	return e.writeConfigUnlocked(cfg)
}

func (e *cliEnv) updateConfig(fn func(*FileConfig) error) error {
	if err := os.MkdirAll(filepath.Dir(e.configPath), 0o700); err != nil {
		return err
	}
	unlock, err := lockConfigFile(e.configPath + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	cfg, err := e.loadConfig()
	if err != nil {
		return err
	}
	if err := fn(&cfg); err != nil {
		return err
	}
	return e.writeConfigUnlocked(cfg)
}

func (e *cliEnv) resolveEndpoint() (baseURL, token, team, ctxName string, err error) {
	cfg, err := e.loadConfig()
	if err != nil {
		return "", "", "", "", err
	}
	ctxName = cmp.Or(e.contextFlag, os.Getenv("IDEKUBE_CONTEXT"), cfg.CurrentContext)
	saved := cfg.Contexts[ctxName]
	baseURL = cmp.Or(e.urlFlag, os.Getenv("IDEKUBE_URL"), saved.URL)
	token = cmp.Or(e.tokenFlag, os.Getenv("IDEKUBE_TOKEN"), saved.Token)
	team = cmp.Or(e.teamFlag, os.Getenv("IDEKUBE_TEAM"), saved.Team)
	return strings.TrimRight(strings.TrimSpace(baseURL), "/"), strings.TrimSpace(token), strings.TrimSpace(team), ctxName, nil
}

func (e *cliEnv) apiClient(requireToken bool) (*client.Client, string, error) {
	baseURL, token, team, _, err := e.resolveEndpoint()
	if err != nil {
		return nil, "", err
	}
	if baseURL == "" {
		return nil, "", errors.New("no IDEKube server configured; run 'idkctl login <url>' or set IDEKUBE_URL")
	}
	if requireToken && token == "" {
		return nil, "", fmt.Errorf("not signed in to %s; run 'idkctl login %s' or set IDEKUBE_TOKEN", baseURL, baseURL)
	}
	return client.New(baseURL, token, client.WithUserAgent("idkctl/"+config.Version)), team, nil
}

func (e *cliEnv) defaultWorkspace(args []string) (string, error) {
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		return strings.TrimSpace(args[0]), nil
	}
	if id := os.Getenv("IDEKUBE_WORKSPACE_ID"); id != "" {
		return id, nil
	}
	return "", errors.New("workspace name or ID is required")
}

func (e *cliEnv) structured() bool {
	return e.output == "json" || e.output == "yaml"
}

func (e *cliEnv) render(data any, tableFn func(w *tabwriter.Writer)) error {
	switch e.output {
	case "json":
		enc := json.NewEncoder(e.stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		return enc.Encode(data)
	case "yaml":
		raw, err := yaml.Marshal(data)
		if err != nil {
			return err
		}
		_, err = e.stdout.Write(raw)
		return err
	default:
		if tableFn == nil {
			enc := json.NewEncoder(e.stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(data)
		}
		tw := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
		tableFn(tw)
		return tw.Flush()
	}
}

func newFlagSet(e *cliEnv, name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	return fs
}

func sortedContextNames(m map[string]ContextConfig) []string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}
