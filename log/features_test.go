package log_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/norastack/gobase/log"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func useDefault(t *testing.T, l *log.Logger) {
	t.Helper()
	previous := log.SetDefault(l)
	t.Cleanup(func() { _ = log.SetDefault(previous).Close() })
}

func TestDefaultLifecycle(t *testing.T) {
	var b bytes.Buffer
	external := newLogger(t, log.Config{Service: "first", Output: &b})
	useDefault(t, external)
	if err := log.Init(log.Config{}); err == nil || log.Default() != external {
		t.Fatal("invalid config replaced default")
	}
	if err := log.Init(log.Config{Service: "second", Output: &b, AddCaller: true}); err != nil {
		t.Fatal(err)
	}
	external.Info("still usable")
	_, _, line, _ := runtime.Caller(0)
	log.Infof("processed %d rows", 7)
	log.Infow("connected", "token", "CANARY", "port", 8080)
	log.Errorw(fmt.Errorf("CANARY: %w", context.DeadlineExceeded), "failed", "status", 504)
	log.Debug("hidden")
	if err := log.SetLevel("debug"); err != nil {
		t.Fatal(err)
	}
	log.Debugw("visible", "count", 2)
	log.Named("worker").Named("purge").Warn("retry")
	log.With(zap.Int("attempt", 1)).Info("bound")
	if err := log.Sync(); err != nil {
		t.Fatal(err)
	}
	got := records(t, &b)
	if len(got) != 7 || strings.Contains(b.String(), "CANARY") || got[0]["service"] != "first" ||
		got[1]["msg"] != "processed 7 rows" || !strings.HasSuffix(got[1]["caller"].(string), fmt.Sprintf("features_test.go:%d", line+1)) ||
		got[2]["token"] != "[REDACTED]" || got[3]["error_code"] != "deadline_exceeded" || got[4]["level"] != "DEBUG" ||
		got[5]["logger"] != "worker.purge" || got[6]["attempt"] != float64(1) {
		t.Fatal(b.String())
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestWrapperAndContext(t *testing.T) {
	type key struct{}
	var b bytes.Buffer
	l := newLogger(t, log.Config{Service: "api", AddCaller: true, Output: &b, ContextFields: map[string]func(context.Context) string{
		"request_id": func(ctx context.Context) string { return ctx.Value(key{}).(string) },
	}})
	ctx := log.NewContext(context.WithValue(t.Context(), key{}, "a"), l.With(zap.Int("worker", 1)))
	wrapper := func() { log.W(ctx).AddCallerSkip(1).Infow("started", "status", 200) }
	_, _, line, _ := runtime.Caller(0)
	wrapper()
	got := records(t, &b)[0]
	if got["request_id"] != "a" || got["worker"] != float64(1) || !strings.HasSuffix(got["caller"].(string), fmt.Sprintf("features_test.go:%d", line+1)) {
		t.Fatal(got)
	}
	if log.FromContext(t.Context()) != log.Default() {
		t.Fatal("missing fallback")
	}
}

func TestConcurrentGlobal(t *testing.T) {
	useDefault(t, newLogger(t, log.Config{Service: "start", Output: io.Discard}))
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			for range 60 {
				if i%3 == 0 {
					if err := log.Init(log.Config{Service: "next", Output: io.Discard}); err != nil {
						t.Error(err)
					}
				} else {
					log.Warnw("retry", "count", 1)
					_ = log.SetLevel("warn")
				}
			}
		})
	}
	wg.Wait()
}

type coded struct{}

func (coded) Error() string   { panic("must not call Error") }
func (coded) LogCode() string { return "quota_exceeded" }

func TestSugarPolicy(t *testing.T) {
	var b bytes.Buffer
	l := newLogger(t, log.Config{Service: "api", Output: &b})
	l.Errorw(coded{}, "denied", "api_key", "CANARY", "details", unsafeObject{})
	l.Warnw("failed", "err", context.Canceled, 42, "CANARY", "unpaired-CANARY")
	l.Infof("data %v and %v", unsafeObject{}, map[string]string{"data": "CANARY"})
	l.Infow("accepted", "service", "CANARY", "rows", 2, "rows", 3)
	got := records(t, &b)
	if len(got) != 4 || strings.Contains(b.String(), "CANARY") || got[0]["error_code"] != "quota_exceeded" ||
		got[1]["error_code"] != "canceled" || got[2]["msg"] != "data [REDACTED] and [REDACTED]" ||
		got[3]["rows"] != float64(2) || l.Stats().RejectedFields != 4 {
		t.Fatal(b.String(), l.Stats())
	}
}

func TestPathsSnapshotAndClose(t *testing.T) {
	dir := t.TempDir()
	file := func(name string) string { return filepath.Join(dir, name) }
	cfg := log.NewConfig("worker")
	cfg.OutputPaths = []string{file("low"), file("all")}
	cfg.HighPriorityOutputPaths = []string{file("high"), file("all")}
	cfg.StacktraceLevel = "error"
	cfg.RedactKeys = []string{"pin"}
	l := newLogger(t, cfg)
	cfg.OutputPaths[0] = "bad"
	snapshot := l.Config()
	snapshot.RedactKeys[0] = "bad"
	if l.Config().OutputPaths[0] != file("low") || l.Config().RedactKeys[0] != "pin" {
		t.Fatal("configuration alias")
	}
	l.Info("ready", zap.Duration("duration_ms", 850*time.Microsecond))
	l.Warn("retry")
	l.Error("stopped")
	for range 2 {
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for path, count := range map[string]int{"low": 1, "high": 2, "all": 3} {
		data, err := os.ReadFile(file(path))
		if err != nil {
			t.Fatal(err)
		}
		got := records(t, bytes.NewBuffer(data))
		if len(got) != count {
			t.Fatal(path, got)
		}
		if path == "all" && (got[0]["duration_ms"] != 0.85 || got[1]["stacktrace"] != nil || !strings.Contains(got[2]["stacktrace"].(string), "TestPathsSnapshotAndClose")) {
			t.Fatal(got)
		}
	}
	l.Info("closed")
	if l.Stats().WriteErrors != 1 {
		t.Fatal(l.Stats())
	}
	if _, err := log.New(log.Config{Service: "worker", OutputPaths: []string{file("valid"), file("absent/fail")}}); err == nil {
		t.Fatal("bad path accepted")
	}
}

func TestJSONSamplingHooksAndColor(t *testing.T) {
	var cfg log.Config
	if err := json.Unmarshal([]byte(`{"service":"s","format":"console","enable_color":true,"sampling":{"tick":"1s","initial":1}}`), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Sampling.Tick != time.Second {
		t.Fatal(cfg)
	}
	cfg.Sampling.Tick = time.Hour
	var b bytes.Buffer
	cfg.Output = &b
	cfg.Hooks = []func(zapcore.Entry) error{func(zapcore.Entry) error { return errors.New("ignored diagnostic") }}
	l := newLogger(t, cfg)
	l.Info("event")
	l.Info("event")
	l.Warn("event")
	if !strings.Contains(b.String(), "\x1b[") || l.Stats().HookErrors != 2 || l.Stats().SampledOut != 1 {
		t.Fatal(b.String(), l.Stats())
	}
}

func TestConfigConflicts(t *testing.T) {
	for _, cfg := range []log.Config{
		{Service: "api", Output: io.Discard, OutputPaths: []string{"stdout"}},
		{Service: "api", EnableColor: true},
		{Service: "api", StacktraceLevel: "fatal"},
		{Service: "api", OutputPaths: []string{"stdout", "stdout"}},
		{Service: "api", HighPriorityOutputPaths: []string{""}},
	} {
		if cfg.Validate() == nil {
			t.Fatal(cfg)
		}
	}
}

func TestStandardBridges(t *testing.T) {
	var b bytes.Buffer
	l := newLogger(t, log.Config{Service: "worker", Output: &b, AddCaller: true, RedactKeys: []string{"profile.email"}, ContextFields: map[string]func(context.Context) string{
		"trace_id": func(context.Context) string { return "id" },
	}})
	s := l.Slog().With("component", "gateway").WithGroup("profile")
	_, _, line, _ := runtime.Caller(0)
	s.InfoContext(t.Context(), "ready", "email", "CANARY", slog.Group("token", "nested", "CANARY"), "status", 200)
	args := []any{"error", context.Canceled, "password", "CANARY", "broken"}
	l.Slog().Warn("failed", args...)
	l.StdLog(slog.LevelError).Print("standard")
	got := records(t, &b)
	if len(got) != 3 || strings.Contains(b.String(), "CANARY") || got[0]["profile.status"] != float64(200) || got[0]["trace_id"] != "id" ||
		!strings.HasSuffix(got[0]["caller"].(string), fmt.Sprintf("features_test.go:%d", line+1)) || got[1]["error_code"] != "canceled" ||
		got[2]["level"] != "ERROR" || got[2]["msg"] != "standard" {
		t.Fatal(b.String())
	}
}

func TestGlobalAndInstanceForms(t *testing.T) {
	var b bytes.Buffer
	l := newLogger(t, log.Config{Service: "gateway", Output: &b, Level: "debug"})
	useDefault(t, l)
	log.Info("typed", zap.Int("count", 3))
	log.Warn("typed")
	log.Error("typed")
	log.Debugf("global %d", 1)
	log.Warnf("global %d", 2)
	log.Errorf("global %d", 3)
	l.Debugf("instance %d", 1)
	l.Warnf("instance %d", 2)
	l.Errorf("instance %d", 3)
	l.W(t.Context()).Debugw("debug", "status", 200)
	log.AddCallerSkip(1).Info("wrapped")
	got := records(t, &b)
	if len(got) != 11 {
		t.Fatal(got)
	}
	for i, level := range []string{"DEBUG", "WARN", "ERROR"} {
		if got[3+i]["level"] != level || got[6+i]["level"] != level ||
			got[3+i]["msg"] != fmt.Sprintf("global %d", i+1) || got[6+i]["msg"] != fmt.Sprintf("instance %d", i+1) {
			t.Fatal(got)
		}
	}
	if err := l.SetLevel("info"); err != nil {
		t.Fatal(err)
	}
	log.Debugf("suppressed %v", unsafeObject{})
	if l.Stats().Written != 11 || l.Stats().RedactedFields != 0 {
		t.Fatal(l.Stats())
	}
}

func TestSamplingConfigRoundTrip(t *testing.T) {
	c := log.NewConfig("svc")
	disabled := false
	c.Sampling = &log.SamplingConfig{Enabled: &disabled, Tick: time.Hour, Initial: 2}
	buf, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var decoded log.Config
	if err := json.Unmarshal(buf, &decoded); err != nil {
		t.Fatal(err)
	}
	decoded.Output = io.Discard
	l := newLogger(t, decoded)
	snapshot := l.Config()
	*snapshot.Sampling.Enabled = true
	if *l.Config().Sampling.Enabled || snapshot.Sampling.Tick != time.Hour {
		t.Fatal(snapshot)
	}
	for range 4 {
		l.Info("repeat")
	}
	if l.Stats().Written != 4 {
		t.Fatal(l.Stats())
	}
	for _, raw := range []string{`{"tick":"abc"}`, `{"initial":"NaN"}`, `{"tick":[]}`} {
		if json.Unmarshal([]byte(raw), &log.SamplingConfig{}) == nil {
			t.Fatal(raw)
		}
	}
}
