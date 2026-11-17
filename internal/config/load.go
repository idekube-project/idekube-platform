package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/cobra"
)

// Source says where configuration comes from; precedence is --set > environment > file > schema defaults.
type Source struct {
	File      string
	Sets      []string
	LookupEnv func(string) (string, bool)
	ReadFile  func(string) ([]byte, error)
}

func NewSource() *Source {
	return &Source{LookupEnv: os.LookupEnv, ReadFile: os.ReadFile}
}

func (s *Source) RegisterFlags(command *cobra.Command) {
	flags := command.PersistentFlags()
	flags.StringVar(&s.File, "config", "", "path of the YAML configuration file")
	flags.StringArrayVar(&s.Sets, "set", nil, "override one configuration key as key=value, for example db.session.statementTimeout=30s (repeatable)")
}

// Load merges every source, resolves ${env:...} and ${file:...} references, validates the result against the schema, and decodes it.
// Invalid configuration yields a *ValidationError that lists every problem.
func Load(source *Source) (*PlatformConfig, error) {
	if source.LookupEnv == nil || source.ReadFile == nil {
		return nil, errors.New("config source needs LookupEnv and ReadFile")
	}
	schema := reflectSchema()
	validator, err := compileValidator(schema)
	if err != nil {
		return nil, err
	}

	doc := map[string]any{}
	var problems []Problem
	if source.File != "" {
		if doc, err = readFile(source); err != nil {
			return nil, err
		}
	}
	leaves := collectLeaves(schema, nil, nil)
	problems = append(problems, applyEnv(doc, leaves, source.LookupEnv, source.Sets)...)
	problems = append(problems, applySets(doc, schema, leaves, source.Sets)...)
	for key, value := range doc {
		doc[key] = normalize(value, key, &problems)
	}
	problems = append(problems, pluginProblems(doc)...)
	applyDefaults(schema, doc)
	defaultPluginTypes(doc)
	resolved, referenceProblems := resolveReferences(doc, source)
	problems = append(problems, referenceProblems...)

	if err := validator.Validate(any(doc)); err != nil {
		found, err := schemaProblems(err, schema, doc, func(path string) bool { return resolved[path] })
		if err != nil {
			return nil, err
		}
		reported := make(map[string]bool, len(problems))
		for _, problem := range problems {
			reported[problem.Path] = true
		}
		for _, problem := range found {
			if !reported[problem.Path] {
				problems = append(problems, problem)
			}
		}
	}
	if len(problems) > 0 {
		return nil, &ValidationError{Problems: sortProblems(problems)}
	}
	config, err := decode(doc)
	if err != nil {
		return nil, err
	}
	if problems := relationProblems(config); len(problems) > 0 {
		return nil, &ValidationError{Problems: sortProblems(problems)}
	}
	return config, nil
}

func decode(doc map[string]any) (*PlatformConfig, error) {
	var config PlatformConfig
	decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		DecodeHook: mapstructure.ComposeDecodeHookFunc(
			mapstructure.StringToTimeDurationHookFunc(),
			mapstructure.TextUnmarshallerHookFunc(),
		),
		ErrorUnused: true,
		MatchName:   func(mapKey, fieldName string) bool { return mapKey == fieldName },
		Result:      &config,
	})
	if err != nil {
		return nil, fmt.Errorf("create config decoder: %w", err)
	}
	if err := decoder.Decode(doc); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	return &config, nil
}

func defaultPluginTypes(doc map[string]any) {
	for _, entry := range pluginEntries(doc) {
		if _, present := entry["type"]; present {
			continue
		}
		if name, ok := entry["name"].(string); ok {
			entry["type"] = name
		}
	}
}

func pluginProblems(doc map[string]any) []Problem {
	var problems []Problem
	for i, entry := range pluginEntries(doc) {
		path := "plugins[" + strconv.Itoa(i) + "].external"
		external, hasExternal := entry["external"]
		settings, _ := external.(map[string]any)
		_, hasCommand := settings["command"]
		_, hasEndpoint := settings["endpoint"]
		switch entry["mode"] {
		case string(PluginModeExternal):
			if hasCommand == hasEndpoint {
				problems = append(problems, Problem{
					Path:    path,
					Message: "needs exactly one of command or endpoint",
					Hint:    "set external.command to launch the plugin, or external.endpoint to connect to a running one",
				})
			}
		case string(PluginModeBuiltin):
			if hasExternal {
				problems = append(problems, Problem{Path: path, Message: "is only valid with mode external", Hint: "remove it, or set mode to external"})
			}
		}
	}
	return problems
}

// pluginEntries yields nil for entries that are not mappings, keeping indices aligned; the schema reports those.
func pluginEntries(doc map[string]any) []map[string]any {
	items, _ := doc["plugins"].([]any)
	entries := make([]map[string]any, len(items))
	for i, item := range items {
		entries[i], _ = item.(map[string]any)
	}
	return entries
}
