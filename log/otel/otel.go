// Package otel provides trace correlation and an optional OpenTelemetry log
// mirror. The application owns the provider and its shutdown.
package otel

import (
	"context"
	"strconv"

	"go.opentelemetry.io/contrib/bridges/otelzap"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// TraceFields returns extractors suitable for log.Config.ContextFields.
// No values are emitted when the context has no valid span.
func TraceFields() map[string]func(context.Context) string {
	return map[string]func(context.Context) string{
		"trace_id": func(ctx context.Context) string {
			sc := trace.SpanContextFromContext(ctx)
			if !sc.IsValid() {
				return ""
			}
			return sc.TraceID().String()
		},
		"span_id": func(ctx context.Context) string {
			sc := trace.SpanContextFromContext(ctx)
			if !sc.IsValid() {
				return ""
			}
			return sc.SpanID().String()
		},
		"trace_flags": func(ctx context.Context) string {
			sc := trace.SpanContextFromContext(ctx)
			if !sc.IsValid() {
				return ""
			}
			return sc.TraceFlags().String()
		},
	}
}

// NewCore creates a mirror for log.Config.Mirror. Use TraceFields alongside it
// to propagate trace IDs without retaining the original request context.
func NewCore(name string, provider otellog.LoggerProvider) zapcore.Core {
	return spanCore{otelzap.NewCore(name, otelzap.WithLoggerProvider(provider))}
}

type spanCore struct{ zapcore.Core }

func (c spanCore) With(fields []zapcore.Field) zapcore.Core {
	return spanCore{c.Core.With(fields)}
}

// Context fields arrive per event so the latest span wins, even on a child
// logger. This pre-write hook belongs only to the mirror's checked entry.
func (c spanCore) Check(e zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	entry := c.Core.Check(e, ce)
	if entry == nil {
		return nil
	}
	return entry.Before(e, attachSpan)
}

func attachSpan(e zapcore.Entry, fields []zapcore.Field) (zapcore.Entry, []zapcore.Field) {
	var sc trace.SpanContextConfig
	for _, f := range fields {
		if f.Type != zapcore.StringType {
			continue
		}
		switch f.Key {
		case "trace_id":
			sc.TraceID, _ = trace.TraceIDFromHex(f.String)
		case "span_id":
			sc.SpanID, _ = trace.SpanIDFromHex(f.String)
		case "trace_flags":
			if flags, err := strconv.ParseUint(f.String, 16, 8); err == nil {
				sc.TraceFlags = trace.TraceFlags(flags)
			}
		}
	}

	if span := trace.NewSpanContext(sc); span.IsValid() {
		ctx := trace.ContextWithSpanContext(context.Background(), span)
		fields = append(fields[:len(fields):len(fields)], zap.Reflect("context", ctx))
	}
	return e, fields
}
