// Package logging configures log/slog. Logs go to stdout only; shipping and
// retention belong to the cluster. How much is logged is a runtime setting,
// so a long-running installation can be quietened or made verbose without a
// restart.
package logging

import (
	"context"
	"log/slog"
	"os"
	"strings"

	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

type Settings struct {
	Level         string `json:"level" enum:",debug,info,warn,error" doc:"Overrides the level the deployment starts with; empty keeps it."`
	AccessLog     string `json:"access_log" enum:"off,errors,all" doc:"Which API requests are logged: none, failed and slow ones, or all."`
	SlowRequestMS int    `json:"slow_request_ms" minimum:"0" doc:"A request taking longer is logged as slow; 0 never is."`
}

var Section = settings.New("logging", "Logging", func() Settings {
	return Settings{AccessLog: "errors", SlowRequestMS: 2000}
})

func parse(level string) (slog.Level, error) {
	var lvl slog.Level
	err := lvl.UnmarshalText([]byte(strings.ReplaceAll(strings.ToUpper(level), "WARNING", "WARN")))
	return lvl, err
}

// leveler is the deployment's level unless the settings override it.
type leveler struct{ base slog.Level }

func (l leveler) Level() slog.Level {
	if override := Section.Get().Level; override != "" {
		if lvl, err := parse(override); err == nil {
			return lvl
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
