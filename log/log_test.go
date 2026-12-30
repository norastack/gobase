package log_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/norastack/gobase/log"
	"go.uber.org/zap"
)

func newLogger(t testing.TB, c log.Config) *log.Logger {
	t.Helper()
	l, err := log.New(c)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func records(t *testing.T, b *bytes.Buffer) []map[string]any {
	t.Helper()
	var result []map[string]any
	for line := range strings.Lines(b.String()) {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("decode %q: %v", line, err)
		}
		result = append(result, entry)
	}
	return result
}

func TestInvalidConfig(t *testing.T) {
	for i, c := range []log.Config{
		{Service: " "},
		{Service: "s", Level: "fatal"},
		{Service: "s", Format: "invalid"},
		{Service: "s", Sampling: &log.SamplingConfig{Initial: 1}},
		{Service: "s", Sampling: &log.SamplingConfig{Tick: time.Second}},
		{Service: "s", Sampling: &log.SamplingConfig{Tick: time.Second, Initial: 2, Thereafter: -1}},
		{Service: "s", ContextFields: map[string]func(context.Context) string{"id": nil}},
		{Service: "s", ContextFields: map[string]func(context.Context) string{"service": func(context.Context) string { return "spoof" }}},
		{Service: "s", RedactKeys: []string{""}},
	} {
		if l, err := log.New(c); l != nil || err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}

func TestSamplingAndRouting(t *testing.T) {
	var low, high bytes.Buffer
	l := newLogger(t, log.Config{Service: "api", Output: &low, HighPriorityOutput: &high, Level: "debug",
		Sampling: &log.SamplingConfig{Tick: time.Hour, Initial: 2, Thereafter: 3}})
	for i := 1; i <= 8; i++ {
		child := l.With(zap.Int("attempt", i))
		child.Info("retry")
		child.Warn("retry")
		child.Error("retry")
	}
	l.Debug("retry")
	l.Info("done")
	got := records(t, &low)
	if len(got) != 6 {
		t.Fatal(low.String())
	}
	for i, n := range []int{1, 2, 5, 8} {
		if got[i]["attempt"] != float64(n) || got[i]["level"] != "INFO" {
			t.Fatal(got)
		}
	}
	if got[4]["level"] != "DEBUG" || got[5]["msg"] != "done" {
		t.Fatal(got)
	}
	got = records(t, &high)
	if len(got) != 16 {
		t.Fatal(high.String())
	}
	for i, v := range got {
		if v["level"] != []string{"WARN", "ERROR"}[i%2] {
			t.Fatal(v)
		}
	}
	if stats := l.Stats(); stats.Written != 22 || stats.SampledOut != 4 {
		t.Fatal(stats)
	}
}

func TestSharedLevelIndependentInstances(t *testing.T) {
	var b bytes.Buffer
	parent := newLogger(t, log.Config{Service: "a", Output: &b})
	child := parent.With(zap.String("component", "worker"))
	other := newLogger(t, log.Config{Service: "b", Output: io.Discard})
	child.Debug("hidden")
	if err := parent.SetLevel("DEBUG"); err != nil {
		t.Fatal(err)
	}
	if err := parent.SetLevel("bogus"); err == nil {
		t.Fatal("invalid level accepted")
	}
	if !child.Enabled(zap.DebugLevel) || other.Enabled(zap.DebugLevel) {
		t.Fatal("unexpected level")
	}
	child.Debug("started")
	if err := child.SetLevel("error"); err != nil {
		t.Fatal(err)
	}
	parent.Warn("hidden")
	parent.Error("failed")
	got := records(t, &b)
	if len(got) != 2 || got[0]["component"] != "worker" || got[1]["component"] != nil || got[1]["msg"] != "failed" {
		t.Fatal(got)
	}
}

func TestGatewayRequest(t *testing.T) {
	type requestKey struct{}
	var b bytes.Buffer
	fields := map[string]func(context.Context) string{
		"request_id": func(ctx context.Context) string {
			id, _ := ctx.Value(requestKey{}).(string)
			return id
		},
	}
	l := newLogger(t, log.Config{Service: "gateway", ContextFields: fields, Output: &b, AddCaller: true})
	delete(fields, "request_id")
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), requestKey{}, "req_7"))
	cancel()
	child := l.With(zap.String("request_id", "spoof"), zap.String("component", "proxy")).WithContext(ctx)
	_, _, line, _ := runtime.Caller(0)
	child.Error("upstream failed",
		zap.String("request_id", "spoof"),
		zap.Int("status", 504), zap.Int("status", 502),
		zap.String("component", "spoof"),
		zap.String("level", "spoof"),
		zap.String("service", "spoof"),
	)
	l.WithContext(t.Context()).Info("ready")
	got := records(t, &b)
	if len(got) != 2 || got[0]["request_id"] != "req_7" || got[0]["status"] != float64(504) || got[1]["request_id"] != nil {
		t.Fatal(got)
	}
	if !strings.HasSuffix(got[0]["caller"].(string), fmt.Sprintf("log_test.go:%d", line+1)) {
		t.Fatal(got)
	}
	if got[0]["schema_version"] != float64(1) || got[0]["service"] != "gateway" || !strings.HasSuffix(got[0]["time"].(string), "Z") {
		t.Fatal(got)
	}
	if strings.Contains(b.String(), "spoof") || strings.Count(b.String(), `"status":`) != 1 || l.Stats().RejectedFields != 6 {
		t.Fatal(b.String(), l.Stats())
	}
}

type unsafeObject struct{}

func (unsafeObject) String() string { panic("unexpected String") }
func (unsafeObject) Error() string  { panic("unexpected Error") }

func TestRedaction(t *testing.T) {
	for _, format := range []string{"console", "json"} {
		t.Run(format, func(t *testing.T) {
			var b bytes.Buffer
			keys := []string{"customer_email"}
			l := newLogger(t, log.Config{Service: "api", Output: &b, Format: format, RedactKeys: keys, ContextFields: map[string]func(context.Context) string{
				"access_token": func(context.Context) string { return "CANARY" },
			}})
			keys[0] = "different"
			args := []zap.Field{
				zap.String("API-Key", "CANARY"), zap.String("customerEmail", "CANARY"), zap.Any("nested", map[string]string{"auth": "CANARY"}),
				zap.ByteString("content", []byte("CANARY")), zap.Error(errors.New("CANARY")), zap.Stringer("value", unsafeObject{}),
				zap.NamedError("failure", unsafeObject{}), zap.String("bad key", "CANARY"), zap.Skip(), zap.Int("duration_ms", 2),
			}
			l.With(zap.String("password", "CANARY")).WithContext(t.Context()).Info("completed", args...)
			if strings.Contains(b.String(), "CANARY") || !strings.Contains(b.String(), "duration_ms") || strings.Count(b.String(), "[REDACTED]") != 9 {
				t.Fatal(b.String())
			}
			if stats := l.Stats(); stats.RedactedFields != 9 || stats.RejectedFields != 1 {
				t.Fatal(stats)
			}
			if args[0].String != "CANARY" {
				t.Fatal("mutated caller's slice")
			}
		})
	}
}

type failingWriter struct{ short bool }

func (w failingWriter) Write(p []byte) (int, error) {
	if w.short {
		return len(p) - 1, nil
	}
	return 0, io.ErrClosedPipe
}
func (w failingWriter) Sync() error { return io.ErrClosedPipe }

func TestFailedWrites(t *testing.T) {
	l := newLogger(t, log.Config{Service: "api", Output: failingWriter{short: true}, HighPriorityOutput: failingWriter{}})
	l.Info("short")
	l.Warn("failed")
	if s := l.Stats(); s.WriteErrors != 2 || s.Written != 0 {
		t.Fatal(s)
	}
	if err := l.Sync(); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
}

func TestCallerOwnsFile(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "app.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	}()
	l := newLogger(t, log.Config{Service: "batch", Output: f})
	l.Warn("retry")
	if err := l.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("still open"); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentLogging(t *testing.T) {
	var b bytes.Buffer
	l := newLogger(t, log.Config{Service: "batch", Output: &b, HighPriorityOutput: &b})
	args := []zap.Field{zap.String("token", "CANARY"), zap.Int("rows", 2)}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			child := l.With(zap.Int("worker", i))
			for j := range 100 {
				if err := l.SetLevel([]string{"debug", "warn"}[j%2]); err != nil {
					t.Error(err)
				}
				child.Info("running", args...)
				child.Warn("retry", args...)
			}
		})
	}
	wg.Wait()
	if got := len(records(t, &b)); got < 800 || uint64(got) != l.Stats().Written || strings.Contains(b.String(), "CANARY") {
		t.Fatal(got, l.Stats())
	}
}

func BenchmarkInfo(b *testing.B) {
	l := newLogger(b, log.Config{Service: "api", Output: io.Discard})
	b.ReportAllocs()
	for b.Loop() {
		l.Info("completed", zap.String("request_id", "abc"), zap.Int("status", 200), zap.Int("duration_ms", 7))
	}
}

func TestDefaults(t *testing.T) {
	config := log.Config{Service: "worker"}
	if err := config.Validate(); err != nil {
		t.Fatal(err)
	}
	l := newLogger(t, config)
	if !l.Enabled(zap.InfoLevel) || l.Enabled(zap.DebugLevel) {
		t.Fatal("unexpected initial level")
	}
	if err := l.Sync(); err != nil {
		t.Fatal(err)
	}
	var nilBuffer *bytes.Buffer
	config.Output = nilBuffer
	if err := config.Validate(); err == nil {
		t.Fatal("accepted typed nil writer")
	}
}

func TestZeroThereafter(t *testing.T) {
	var b bytes.Buffer
	l := newLogger(t, log.Config{Service: "worker", Output: &b, Level: "info", Sampling: &log.SamplingConfig{Tick: time.Hour, Initial: 1}})
	for range 4 {
		l.WithContext(t.Context()).Info("tick", zap.String("", "invalid"))
	}
	if s := l.Stats(); s.Written != 1 || s.SampledOut != 3 || s.RejectedFields != 1 {
		t.Fatal(s)
	}
}

func TestDefaultSamplingOff(t *testing.T) {
	l := newLogger(t, log.Config{Service: "worker", Output: io.Discard})
	for range 200 {
		l.Info("job completed")
	}
	if s := l.Stats(); s.Written != 200 || s.SampledOut != 0 {
		t.Fatal(s)
	}
}
