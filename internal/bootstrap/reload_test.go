package bootstrap

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/idekube-project/idekube-platform/internal/core/observability"
)

// FR-OBS-003: a reload applies only the log level; an invalid reloaded configuration keeps the current level.
func TestReloadLogLevel(t *testing.T) {
	src := source(t, keyProviderEntry+"observability:\n  logging:\n    level: info\n")
	level := new(slog.LevelVar)
	var logs bytes.Buffer
	p := &Process{source: src, level: level, Logger: observability.NewLogger(&logs, level, ComponentServer)}

	steps := []struct {
		name    string
		file    string
		want    slog.Level
		logLine string
	}{
		{"unchanged", keyProviderEntry + "observability:\n  logging:\n    level: info\n", slog.LevelInfo, "log level unchanged"},
		{"changed", keyProviderEntry + "observability:\n  logging:\n    level: debug\n", slog.LevelDebug, "changing the log level"},
		{"invalid level", keyProviderEntry + "observability:\n  logging:\n    level: verbose\n", slog.LevelDebug, "keeping the current log level"},
		{"unreadable file", "", slog.LevelDebug, "keeping the current log level"},
		{"other keys change too", keyProviderEntry + "server:\n  listen: \":1\"\nobservability:\n  logging:\n    level: warn\n", slog.LevelWarn, "changing the log level"},
	}
	for _, step := range steps {
		logs.Reset()
		if step.file == "" {
			if err := os.Remove(src.File); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(src.File, []byte(step.file), 0o600); err != nil {
			t.Fatal(err)
		}
		p.ReloadLogLevel(context.Background())
		if got := level.Level(); got != step.want {
			t.Errorf("%s: level = %s, want %s", step.name, got, step.want)
		}
		if !strings.Contains(logs.String(), step.logLine) {
			t.Errorf("%s: logs %q lack %q", step.name, logs.String(), step.logLine)
		}
	}
}
