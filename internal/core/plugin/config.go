package plugin

import (
	"encoding/json"
	"fmt"
	"time"
)

type PluginMode string

const (
	PluginModeBuiltin  PluginMode = "builtin"
	PluginModeExternal PluginMode = "external"
)

// PluginConfig is one entry of the main configuration's plugins list.
type PluginConfig struct {
	// Index is the entry's position in the plugins list; error messages name the entry as plugins[Index].
	Index int
	// Path, when set, names the entry in error messages instead, for entries configured outside the plugins list.
	Path string
	Name string
	// Type names the builtin implementation; empty means Name.
	Type           string
	ExtensionPoint string
	Mode           PluginMode
	Enabled        bool
	Required       bool
	// Timeout overrides the extension point's default per-call deadline when positive.
	Timeout  time.Duration
	External ExternalPluginConfig
	// Config is validated against the plugin's schema by Point.Build.
	Config json.RawMessage
}

type ExternalPluginConfig struct {
	Command        []string
	Endpoint       string
	TLS            PluginTLSConfig
	StartupTimeout time.Duration
}

type PluginTLSConfig struct {
	CAFile   string
	CertFile string
	KeyFile  string
}

func (c PluginConfig) path() string {
	if c.Path != "" {
		return c.Path
	}
	return fmt.Sprintf("plugins[%d]", c.Index)
}

func (c PluginConfig) implementation() string {
	if c.Type != "" {
		return c.Type
	}
	return c.Name
}
