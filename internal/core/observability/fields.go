package observability

import (
	"context"
	"log/slog"

	"go.opentelemetry.io/otel/trace"
)

const (
	FieldTimestamp   = "ts"
	FieldLevel       = slog.LevelKey
	FieldMessage     = slog.MessageKey
	FieldComponent   = "component"
	FieldRequestID   = "request_id"
	FieldTraceID     = "trace_id"
	FieldSpanID      = "span_id"
	FieldUserID      = "user_id"
	FieldTeamID      = "team_id"
	FieldWorkspaceID = "workspace_id"
	FieldInstanceID  = "instance_id"
	FieldClusterID   = "cluster_id"
	FieldShardID     = "shard_id"
	FieldEpoch       = "epoch"
	FieldError       = "err"
)

type logFieldsKey struct{}

// logFields is stored by value so every With* call derives a new context without mutating its parent.
type logFields struct {
	requestID, userID, teamID, workspaceID, instanceID, clusterID, shardID string
	epoch                                                                  int64
	hasEpoch                                                               bool
}

func fieldsFrom(ctx context.Context) logFields {
	if ctx == nil {
		return logFields{}
	}
	fields, _ := ctx.Value(logFieldsKey{}).(logFields)
	return fields
}

func withFields(ctx context.Context, update func(*logFields)) context.Context {
	fields := fieldsFrom(ctx)
	update(&fields)
	return context.WithValue(ctx, logFieldsKey{}, fields)
}

func WithRequestID(ctx context.Context, requestID string) context.Context {
	return withFields(ctx, func(f *logFields) { f.requestID = requestID })
}

func WithUserID(ctx context.Context, userID string) context.Context {
	return withFields(ctx, func(f *logFields) { f.userID = userID })
}

func WithTeamID(ctx context.Context, teamID string) context.Context {
	return withFields(ctx, func(f *logFields) { f.teamID = teamID })
}

func WithWorkspaceID(ctx context.Context, workspaceID string) context.Context {
	return withFields(ctx, func(f *logFields) { f.workspaceID = workspaceID })
}

func WithInstanceID(ctx context.Context, instanceID string) context.Context {
	return withFields(ctx, func(f *logFields) { f.instanceID = instanceID })
}

func WithClusterID(ctx context.Context, clusterID string) context.Context {
	return withFields(ctx, func(f *logFields) { f.clusterID = clusterID })
}

func WithShardID(ctx context.Context, shardID string) context.Context {
	return withFields(ctx, func(f *logFields) { f.shardID = shardID })
}

func WithEpoch(ctx context.Context, epoch int64) context.Context {
	return withFields(ctx, func(f *logFields) { f.epoch, f.hasEpoch = epoch, true })
}

func RequestID(ctx context.Context) string {
	return fieldsFrom(ctx).requestID
}

// TraceID returns the hex trace ID of the span in ctx, or "" when ctx carries no valid span.
func TraceID(ctx context.Context) string {
	spanContext := spanContextFrom(ctx)
	if !spanContext.IsValid() {
		return ""
	}
	return spanContext.TraceID().String()
}

func spanContextFrom(ctx context.Context) trace.SpanContext {
	if ctx == nil {
		return trace.SpanContext{}
	}
	return trace.SpanContextFromContext(ctx)
}

func (f logFields) overriddenBy(override logFields) logFields {
	pick := func(base, over string) string {
		if over != "" {
			return over
		}
		return base
	}
	merged := logFields{
		requestID:   pick(f.requestID, override.requestID),
		userID:      pick(f.userID, override.userID),
		teamID:      pick(f.teamID, override.teamID),
		workspaceID: pick(f.workspaceID, override.workspaceID),
		instanceID:  pick(f.instanceID, override.instanceID),
		clusterID:   pick(f.clusterID, override.clusterID),
		shardID:     pick(f.shardID, override.shardID),
		epoch:       f.epoch,
		hasEpoch:    f.hasEpoch,
	}
	if override.hasEpoch {
		merged.epoch, merged.hasEpoch = override.epoch, true
	}
	return merged
}

func (f logFields) appendAttrs(attrs []slog.Attr) []slog.Attr {
	for _, field := range []struct{ key, value string }{
		{FieldRequestID, f.requestID},
		{FieldUserID, f.userID},
		{FieldTeamID, f.teamID},
		{FieldWorkspaceID, f.workspaceID},
		{FieldInstanceID, f.instanceID},
		{FieldClusterID, f.clusterID},
		{FieldShardID, f.shardID},
	} {
		if field.value != "" {
			attrs = append(attrs, slog.String(field.key, field.value))
		}
	}
	if f.hasEpoch {
		attrs = append(attrs, slog.Int64(FieldEpoch, f.epoch))
	}
	return attrs
}

// contextAttrs merges the fields of the context a logger was bound to with those of the call context; the call context wins.
func contextAttrs(bound, call context.Context) []slog.Attr {
	attrs := fieldsFrom(bound).overriddenBy(fieldsFrom(call)).appendAttrs(nil)
	spanContext := spanContextFrom(call)
	if !spanContext.IsValid() {
		spanContext = spanContextFrom(bound)
	}
	if spanContext.IsValid() {
		attrs = append(attrs,
			slog.String(FieldTraceID, spanContext.TraceID().String()),
			slog.String(FieldSpanID, spanContext.SpanID().String()))
	}
	return attrs
}
