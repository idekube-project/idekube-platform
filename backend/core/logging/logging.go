// Package logging configures log/slog. Logs go to stdout only; shipping and
// retention belong to the cluster.
package logging

import (
	"log/slog"
	"os"
	"strings"
)

// Setup installs the default logger. JSON lines carry time, level, logger
// and message, the fields the chart's filebeat decodes.
func Setup(level string, asJSON bool) error {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(strings.ReplaceAll(strings.ToUpper(level), "WARNING", "WARN"))); err != nil {
		return err
	}
	options := &slog.HandlerOptions{Level: lvl, ReplaceAttr: replace}
	var handler slog.Handler = slog.NewTextHandler(os.Stdout, options)
	if asJSON {
		handler = slog.NewJSONHandler(os.Stdout, options)
	}
	slog.SetDefault(slog.New(handler))
	return nil
}

func replace(groups []string, attr slog.Attr) slog.Attr {
	if len(groups) > 0 {
		return attr
	}
	switch attr.Key {
	case slog.MessageKey:
		attr.Key = "message"
	case slog.LevelKey:
		if attr.Value.Any().(slog.Level) == slog.LevelWarn {
			attr.Value = slog.StringValue("WARNING")
		}
	}
	return attr
}

// For returns the logger of one component, named in the "logger" field.
func For(name string) *slog.Logger {
	return slog.Default().With("logger", name)
}
