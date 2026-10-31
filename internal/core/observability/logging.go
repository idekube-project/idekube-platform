package observability

import (
	"context"
	"io"
	"log/slog"
	"slices"
)

// NewLogHandler returns the platform JSON handler. Redaction is always on; pass a *slog.LevelVar to adjust the level at runtime.
func NewLogHandler(w io.Writer, level slog.Leveler) slog.Handler {
	base := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: replaceAttr})
	return &logHandler{base: base, grouped: base}
}

func NewLogger(w io.Writer, level slog.Leveler, component string) *slog.Logger {
	return slog.New(NewLogHandler(w, level)).With(FieldComponent, component)
}

type loggerKey struct{}

func WithLogger(ctx context.Context, logger *slog.Logger) context.Context {
	return context.WithValue(ctx, loggerKey{}, logger)
}

// Logger returns the logger carried by ctx (slog.Default() when there is none). A platform logger is bound to ctx,
// so its records carry the request and entity fields of ctx even when logged without a context.
func Logger(ctx context.Context) *slog.Logger {
	logger, ok := ctx.Value(loggerKey{}).(*slog.Logger)
	if !ok {
		logger = slog.Default()
	}
	handler, ok := logger.Handler().(*logHandler)
	if !ok {
		return logger
	}
	bound := *handler
	bound.bound = ctx
	return slog.New(&bound)
}

func replaceAttr(groups []string, a slog.Attr) slog.Attr {
	if len(groups) == 0 && a.Key == slog.TimeKey && a.Value.Kind() == slog.KindTime {
		return slog.Time(FieldTimestamp, a.Value.Time().UTC())
	}
	return RedactAttr(groups, a)
}

// handlerStep is one WithAttrs or WithGroup call made after the first group was opened.
type handlerStep struct {
	group string
	attrs []slog.Attr
}

// logHandler injects the context fields at the top level of every record, also below groups opened with WithGroup.
type logHandler struct {
	base    slog.Handler
	grouped slog.Handler
	steps   []handlerStep
	bound   context.Context
}

func (h *logHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.base.Enabled(ctx, level)
}

func (h *logHandler) Handle(ctx context.Context, r slog.Record) error {
	attrs := contextAttrs(h.bound, ctx)
	if len(attrs) == 0 {
		return h.grouped.Handle(ctx, r)
	}
	if len(h.steps) == 0 {
		r = r.Clone()
		r.AddAttrs(attrs...)
		return h.base.Handle(ctx, r)
	}
	handler := h.base.WithAttrs(attrs)
	for _, step := range h.steps {
		if step.group != "" {
			handler = handler.WithGroup(step.group)
		} else {
			handler = handler.WithAttrs(step.attrs)
		}
	}
	return handler.Handle(ctx, r)
}

func (h *logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	next := *h
	if len(h.steps) == 0 {
		next.base = h.base.WithAttrs(attrs)
		next.grouped = next.base
		return &next
	}
	next.steps = append(slices.Clip(h.steps), handlerStep{attrs: attrs})
	next.grouped = h.grouped.WithAttrs(attrs)
	return &next
}

func (h *logHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	next := *h
	next.steps = append(slices.Clip(h.steps), handlerStep{group: name})
	next.grouped = h.grouped.WithGroup(name)
	return &next
}
