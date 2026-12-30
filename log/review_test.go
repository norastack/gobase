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
	"strings"
	"testing"
	"testing/slogtest"
	"time"

	"github.com/norastack/gobase/log"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestNamespacesAreInherited(t *testing.T) {
	for _, format := range []string{"json", "console"} {
		t.Run(format, func(t *testing.T) {
			var b bytes.Buffer
			m, events := observer.New(zap.DebugLevel)
			l := newLogger(t, log.Config{Service: "test", Format: format, Output: &b, Mirror: m, RedactKeys: []string{"tenant.private"}})
			l.Info("inline", zap.Namespace("token"), zap.String("value", "CANARY"))
			child := l.With(zap.Namespace("tenant")).With(zap.Namespace("private"))
			child.With(zap.String("value", "CANARY")).Named("api").Infow("bound", "key", "CANARY")
			l.With(zap.Namespace("bad key")).Warn("invalid", zap.String("name", "CANARY"))
			l.With(zap.Namespace("public")).Info("public", zap.String("name", "demo"))
			l.Info("root", zap.String("name", "root"))
			if strings.Contains(b.String(), "CANARY") || !strings.Contains(b.String(), "public.name") || !strings.Contains(b.String(), `"name"`) {
				t.Fatal(b.String())
			}
			for _, e := range events.All() {
				if strings.Contains(fmt.Sprint(e.ContextMap()), "CANARY") {
					t.Fatal(e.ContextMap())
				}
			}
			if events.Len() != 5 || l.Stats().RedactedFields != 3 {
				t.Fatal(events.Len(), l.Stats())
			}
		})
	}
}

type nilCode struct{ code string }

func (e *nilCode) Error() string   { return e.code }
func (e *nilCode) LogCode() string { return e.code }

type wraps struct{ err error }

func (w wraps) Error() string { return "CANARY" }
func (w wraps) Unwrap() error { return w.err }

func TestTypedNilErrors(t *testing.T) {
	var b bytes.Buffer
	l := newLogger(t, log.Config{Service: "test", Output: &b})
	var path *os.PathError
	var coded *nilCode
	for _, err := range []error{path, coded, wraps{path}, wraps{coded}} {
		l.Errorw(err, "event")
		l.Warnw("event", "err", err)
		l.Slog().Error("event", "error", err)
	}
	if strings.Contains(b.String(), "CANARY") || strings.Count(b.String(), `"error_code":"unknown"`) != 12 {
		t.Fatal(b.String())
	}
}

func TestStrictConfig(t *testing.T) {
	for _, input := range []string{
		`{"service":"x","sampling":{"enabeld":false,"tick":"1s","initial":1}}`,
		`{"service":"x","sampling":{"enabled":false,"enabled":true}}`,
		`{"service":"x","redact-keys":["account"]}`,
		`{"service":"x","output-paths":["stderr"]}`,
		`{"service":"x","level":"info","level":"debug"}`,
		`{"service":"x","Level":"warn"}`,
		`{"service":"x","sampling":{"enabled":null}}`,
		`{"service":"x","redact_keys":null}`,
	} {
		c := log.NewConfig("original")
		if err := json.Unmarshal([]byte(input), &c); err == nil || c.Service != "original" {
			t.Errorf("bad update %q: %+v", input, c)
		}
	}
	for _, s := range []string{`{}`, `{"service":"x"}{}`, `{"service":"x","level":"invalid"}`} {
		if _, err := log.DecodeConfig(strings.NewReader(s)); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	c, err := log.DecodeConfig(strings.NewReader(`{"service":"x","sampling":{"enabled":false,"tick":"1s","initial":1}}`))
	if err != nil {
		t.Fatal(err)
	}
	c.Output = io.Discard
	l := newLogger(t, c)
	for range 3 {
		l.Info("event")
	}
	if l.Stats().Written != 3 {
		t.Fatal(l.Stats())
	}
}

type paused struct{ started, release chan struct{} }

func (w paused) Write(p []byte) (int, error) { close(w.started); <-w.release; return len(p), nil }

func TestIndependentRoutesAndClose(t *testing.T) {
	normal := paused{make(chan struct{}), make(chan struct{})}
	l := newLogger(t, log.Config{Service: "test", Output: normal, HighPriorityOutput: io.Discard})
	go l.Info("normal")
	<-normal.started
	done := make(chan struct{})
	go func() { l.Error("urgent"); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		close(normal.release)
		t.Fatal("normal route blocks priority")
	}
	closed := make(chan error, 1)
	go func() { closed <- l.Close() }()
	select {
	case err := <-closed:
		close(normal.release)
		t.Fatal("close did not drain write", err)
	case <-time.After(10 * time.Millisecond):
	}
	close(normal.release)
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if l.Stats().Written != 2 {
		t.Fatal(l.Stats())
	}
}

func TestMirrorFailureAndClosedLogger(t *testing.T) {
	m := zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(failingWriter{}), zap.InfoLevel)
	var calls int
	l := newLogger(t, log.Config{Service: "test", Output: io.Discard, Mirror: m, Hooks: []func(zapcore.Entry) error{func(zapcore.Entry) error { calls++; return nil }}})
	child := l.With(zap.Int("x", 1))
	child.Info("sent")
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	child.Errorw(context.Canceled, "closed")
	child.Errorf("closed")
	child.Error("closed")
	child.Slog().Error("closed")
	s := child.Stats()
	if child.Enabled(zap.ErrorLevel) || calls != 1 || s.Written != 1 || s.MirrorErrors != 1 || s.LateWrites != 3 {
		t.Fatal(calls, s)
	}
}

func TestRetireError(t *testing.T) {
	useDefault(t, newLogger(t, log.Config{Service: "original", Output: io.Discard}))
	if err := log.Init(log.Config{Service: "old", Output: failingWriter{}}); err != nil {
		t.Fatal(err)
	}
	err := log.Init(log.Config{Service: "new", Output: io.Discard})
	var retire *log.RetireError
	if !errors.As(err, &retire) || !errors.Is(err, io.ErrClosedPipe) || log.Default().Config().Service != "new" {
		t.Fatal(err)
	}
}

// Reconstruct groups from the documented flat wire representation. Run the
// full standard conformance suite in trusted LogValuer mode.
func TestSlogContract(t *testing.T) {
	var b bytes.Buffer
	l := newLogger(t, log.Config{Service: "test", Output: &b, ResolveLogValuers: true})
	err := slogtest.TestHandler(l.Slog().Handler(), func() []map[string]any {
		rows := records(t, &b)
		for _, row := range rows {
			for k, v := range row {
				if !strings.Contains(k, ".") {
					continue
				}
				delete(row, k)
				path := strings.Split(k, ".")
				current := row
				for _, p := range path[:len(path)-1] {
					if current[p] == nil {
						current[p] = map[string]any{}
					}
					current = current[p].(map[string]any)
				}
				current[path[len(path)-1]] = v
			}
		}
		return rows
	})
	if err != nil {
		t.Fatal(err)
	}
}

type valuer func() slog.Value

func (v valuer) LogValue() slog.Value { return v() }

func TestSlogValuerPolicy(t *testing.T) {
	for _, trusted := range []bool{false, true} {
		var b bytes.Buffer
		l := newLogger(t, log.Config{Service: "svc", ResolveLogValuers: trusted, Output: &b})
		called := 0
		v := valuer(func() slog.Value { called++; return slog.StringValue("ok") })
		l.Slog().Info("event", "password", v, "public", v)
		if trusted && called != 1 || !trusted && called != 0 {
			t.Fatal(called, b.String())
		}
	}
}

func FuzzConfig(f *testing.F) {
	f.Add([]byte(`{"service":"worker","sampling":{"tick":"1s","initial":2}}`))
	f.Add([]byte(`{"service":"worker","sampling":{"enabeld":true}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := log.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return
		}
		out, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := log.DecodeConfig(bytes.NewReader(out)); err != nil {
			t.Fatal(err)
		}
	})
}

func FuzzNamespace(f *testing.F) {
	f.Add("value")
	f.Add("nested.password")
	f.Fuzz(func(t *testing.T, key string) {
		if len(key) > 300 {
			return
		}
		var b bytes.Buffer
		l := newLogger(t, log.Config{Service: "svc", Output: &b})
		l.With(zap.Namespace("Access_Token")).Infow("event", key, "#CANARY#")
		if !json.Valid(b.Bytes()) || bytes.Contains(b.Bytes(), []byte("#CANARY#")) {
			t.Fatal(b.String())
		}
	})
}
