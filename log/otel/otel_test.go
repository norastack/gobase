package otel_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go.uber.org/zap"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/norastack/gobase/log"
	adapter "github.com/norastack/gobase/log/otel"
	"go.opentelemetry.io/otel/log/logtest"
	"go.opentelemetry.io/otel/trace"
)

func TestSanitizedMirror(t *testing.T) {
	var b bytes.Buffer
	recorder := logtest.NewRecorder()
	l, err := log.New(log.Config{Service: "svc", Output: &b, ContextFields: adapter.TraceFields(), Mirror: adapter.NewCore("demo", recorder), Sampling: &log.SamplingConfig{Tick: time.Hour, Initial: 1}})
	if err != nil {
		t.Fatal(err)
	}
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, TraceFlags: trace.FlagsSampled})
	ctx := trace.ContextWithSpanContext(t.Context(), sc)
	s := l.Slog()
	s.DebugContext(ctx, "hidden")
	for range 3 {
		s.InfoContext(ctx, "sample", "token", "CANARY")
	}
	s.WarnContext(ctx, "sample", "password", "CANARY")
	l.WithContext(context.Background()).Error("plain")
	var events []logtest.Record
	for _, rs := range recorder.Result() {
		events = append(events, rs...)
	}
	if len(events) != 3 || l.Stats().SampledOut != 2 || strings.Contains(b.String(), "CANARY") {
		t.Fatal(events, b.String())
	}
	for i, e := range events {
		got := trace.SpanContextFromContext(e.Context)
		if i == 2 {
			if got.IsValid() {
				t.Error("retained stale span")
			}
			continue
		}
		attrs := fmt.Sprint(e.Attributes)
		if !got.Equal(sc) || strings.Contains(attrs, "CANARY") || !strings.Contains(attrs, "[REDACTED]") {
			t.Fatal(got, attrs)
		}
	}
}

func TestCrossOutputUnitsAndCurrentSpan(t *testing.T) {
	var b bytes.Buffer
	recorder := logtest.NewRecorder()
	l, err := log.New(log.Config{Service: "svc", Output: &b, ContextFields: adapter.TraceFields(), Mirror: adapter.NewCore("probe", recorder)})
	if err != nil {
		t.Fatal(err)
	}
	span := func(id byte) trace.SpanContext {
		return trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{5}, SpanID: trace.SpanID{id}, TraceFlags: 3})
	}
	outer := trace.ContextWithSpanContext(t.Context(), span(1))
	inner := trace.ContextWithSpanContext(outer, span(2))
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.FixedZone("test", 3600))
	child := l.WithContext(outer).With(zap.Duration("bound_ms", 3*time.Millisecond))
	child.Slog().InfoContext(inner, "child", slog.Duration("duration_ms", 850*time.Microsecond), slog.Time("at", at))
	child.WithContext(inner).With(zap.Namespace("token")).Info("secret", zap.String("value", "CANARY"))
	child.Info("parent", zap.Duration("duration_ms", 850*time.Microsecond), zap.Time("at", at))
	var events []logtest.Record
	for _, rs := range recorder.Result() {
		events = append(events, rs...)
	}
	if len(events) != 3 {
		t.Fatal(events)
	}
	decoder := json.NewDecoder(&b)
	for i, e := range events {
		var local map[string]any
		if err := decoder.Decode(&local); err != nil {
			t.Fatal(err)
		}
		attrs := map[string]any{}
		for _, a := range e.Attributes {
			attrs[string(a.Key)] = a.Value.AsInterface()
		}
		want := span(2)
		if i == 2 {
			want = span(1)
		}
		if !trace.SpanContextFromContext(e.Context).Equal(want) || local["span_id"] != want.SpanID().String() {
			t.Fatal(i, local, attrs)
		}
		if local["bound_ms"] != 3.0 || attrs["bound_ms"] != 3.0 {
			t.Fatal(i, local, attrs)
		}
		if i == 1 {
			if local["token.value"] != "[REDACTED]" || attrs["token.value"] != "[REDACTED]" {
				t.Fatal(i, local, attrs)
			}
		} else if local["duration_ms"] != 0.85 || attrs["duration_ms"] != 0.85 || local["at"] != "2026-01-01T11:00:00Z" || attrs["at"] != local["at"] {
			t.Fatal(i, local, attrs)
		}
	}
}
