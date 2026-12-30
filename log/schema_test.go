package log_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/norastack/gobase/log"
	"go.uber.org/zap"
)

// Compare final JSON, including numeric types and duplicate keys. Volatile
// timestamps are checked independently of the frozen fixture.
func TestWireSchemaV1(t *testing.T) {
	fixture, err := os.ReadFile("testdata/event-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	if err := json.Unmarshal(fixture, &want); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	l := newLogger(t, log.Config{Service: "worker", Output: &b, ContextFields: map[string]func(context.Context) string{
		"request_id": func(context.Context) string { return "req_1" },
	}}).With(zap.String("component", "purge"))
	const msg = "batch completed"
	const d = 850 * time.Microsecond
	l.WithContext(t.Context()).Info(msg, zap.Duration("duration_ms", d), zap.Int("rows", 2), zap.Namespace("auth"), zap.String("token", "fake"))
	l.WithContext(t.Context()).Infow(msg, "duration_ms", d, "rows", 2, "auth.token", "fake", "rows", 4)
	l.Slog().InfoContext(t.Context(), msg, slog.Duration("duration_ms", d), slog.Int("rows", 2), slog.Group("auth", "token", "fake"))
	dec := json.NewDecoder(&b)
	for i := range 3 {
		if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
			t.Fatalf("entry %d: %v %v", i, tok, err)
		}
		got := make(map[string]any)
		for dec.More() {
			tok, err := dec.Token()
			if err != nil {
				t.Fatal(err)
			}
			key := tok.(string)
			if _, dup := got[key]; dup {
				t.Fatal("duplicate key", key)
			}
			var val any
			if err := dec.Decode(&val); err != nil {
				t.Fatal(err)
			}
			got[key] = val
		}
		if _, err := dec.Token(); err != nil {
			t.Fatal(err)
		}
		stamp, err := time.Parse(time.RFC3339Nano, got["time"].(string))
		if err != nil || stamp.Location() != time.UTC {
			t.Fatal(got)
		}
		delete(got, "time")
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("entry %d: got %v want %v", i, got, want)
		}
	}
	if dec.More() {
		t.Fatal("unexpected event")
	}
}
