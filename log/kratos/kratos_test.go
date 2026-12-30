package kratos_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	klog "github.com/go-kratos/kratos/v2/log"
	"github.com/norastack/gobase/log"
	adapter "github.com/norastack/gobase/log/kratos"
)

func TestHelper(t *testing.T) {
	type key struct{}
	var b bytes.Buffer
	l, err := log.New(log.Config{Service: "svc", Output: &b, ContextFields: map[string]func(context.Context) string{
		"request_id": func(ctx context.Context) string { id, _ := ctx.Value(key{}).(string); return id },
	}})
	if err != nil {
		t.Fatal(err)
	}
	a := adapter.New(l)
	h := klog.NewHelper(klog.With(a, "component", "api"))
	h.WithContext(context.WithValue(t.Context(), key{}, "req_99")).Infow("msg", "served", "token", "CANARY", "status", 200)
	if err := a.Log(klog.LevelWarn, "CANARY"); err == nil {
		t.Fatal("invalid pair")
	}
	if err := a.Log(klog.LevelFatal, "msg", "failed"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"msg":"served"`, `"request_id":"req_99"`, `"status":200`, `"level":"ERROR"`} {
		if !strings.Contains(b.String(), want) {
			t.Fatal(b.String())
		}
	}
	if strings.Contains(b.String(), "CANARY") || l.Stats().Written != 2 {
		t.Fatal(b.String())
	}
}

func TestLevels(t *testing.T) {
	var b bytes.Buffer
	l, err := log.New(log.Config{Service: "server", Output: &b, Level: "debug"})
	if err != nil {
		t.Fatal(err)
	}
	a := adapter.New(l)
	if a.Log(klog.LevelInfo, 42, "CANARY") == nil || a.Log(klog.Level(50), "msg", "CANARY") == nil {
		t.Fatal("accepted malformed record")
	}
	for _, level := range []klog.Level{klog.LevelDebug, klog.LevelInfo, klog.LevelWarn, klog.LevelError} {
		if err := a.Log(level, "msg", "event"); err != nil {
			t.Fatal(err)
		}
	}
	if l.Stats().Written != 4 || strings.Contains(b.String(), "CANARY") {
		t.Fatal(b.String())
	}
}
