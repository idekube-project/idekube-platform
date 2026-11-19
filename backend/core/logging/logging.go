// Package logging configures log/slog. Logs go to stdout only; shipping and
// retention belong to the cluster.
package logging

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
)

func parse(level string) (slog.Level, error) {
	var lvl slog.Level
	err := lvl.UnmarshalText([]byte(strings.ReplaceAll(strings.ToUpper(level), "WARNING", "WARN")))
	return lvl, err
}

// followed, when set, is asked on every record for a level that replaces
// the deployment's, so that it can change at runtime.
var followed atomic.Pointer[func() string]

// Follow has the level follow what override names, e.g. a runtime setting.
func Follow(override func() string) {
	followed.Store(&override)
}

// leveler is the deployment's level unless what is followed names another.
type leveler struct {
	base slog.Level
}

func (l leveler) Level() slog.Level {
	if override := followed.Load(); override != nil {
		if name := (*override)(); name != "" {
			if lvl, err := parse(name); err == nil {
				return lvl
			}
		}
	}
	return l.base
}

// Setup installs the default logger. JSON lines carry time, level, logger
// and message, the fields the chart's filebeat decodes.
func Setup(level string, asJSON bool) error {
	lvl, err := parse(level)
	if err != nil {
		return err
	}
	options := &slog.HandlerOptions{Level: leveler{base: lvl}, ReplaceAttr: replace}
	var handler slog.Handler = slog.NewTextHandler(os.Stdout, options)
	if asJSON {
		handler = slog.NewJSONHandler(os.Stdout, options)
	}
	slog.SetDefault(slog.New(requests{handler}))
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

type requestKey struct{}

// WithRequest tags what is logged in ctx with the id of the request it serves.
func WithRequest(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestKey{}, id)
}

// Request is the id of the request ctx serves; empty outside a request.
func Request(ctx context.Context) string {
	id, _ := ctx.Value(requestKey{}).(string)
	return id
}

// requests adds the request id to records logged with a request's context.
type requests struct{ slog.Handler }

func (h requests) Handle(ctx context.Context, record slog.Record) error {
	if id := Request(ctx); id != "" {
		record.AddAttrs(slog.String("request_id", id))
	}
	return h.Handler.Handle(ctx, record)
}

func (h requests) WithAttrs(attrs []slog.Attr) slog.Handler {
	return requests{h.Handler.WithAttrs(attrs)}
}

func (h requests) WithGroup(name string) slog.Handler {
	return requests{h.Handler.WithGroup(name)}
}
