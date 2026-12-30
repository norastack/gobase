package gorm_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/norastack/gobase/log"
	adapter "github.com/norastack/gobase/log/gorm"
	"gorm.io/gorm"
	gl "gorm.io/gorm/logger"
)

func TestTracePolicy(t *testing.T) {
	var b bytes.Buffer
	l, err := log.New(log.Config{Service: "db", Output: &b, ContextFields: map[string]func(context.Context) string{"request_id": func(context.Context) string { return "req" }}})
	if err != nil {
		t.Fatal(err)
	}
	g := adapter.New(l, adapter.Config{IgnoreRecordNotFound: true})
	calls := 0
	fc := func() (string, int64) { calls++; return "SELECT CANARY", 2 }
	ctx := t.Context()
	slow := time.Now().Add(-time.Second)
	g.Trace(ctx, time.Now(), fc, nil)
	g.Trace(ctx, slow, fc, gorm.ErrRecordNotFound)
	g.LogMode(gl.Silent).Trace(ctx, slow, fc, errors.New("CANARY"))
	if calls != 0 {
		t.Fatal("unexpected SQL evaluation")
	}
	g.Trace(ctx, slow, fc, nil)
	g.Trace(ctx, slow, fc, errors.New("CANARY"))
	g.LogMode(gl.Info).Trace(ctx, time.Now(), fc, nil)
	if calls != 3 || strings.Contains(b.String(), "CANARY") || strings.Count(b.String(), `"request_id":"req"`) != 3 ||
		!strings.Contains(b.String(), `"rows_affected":2`) || !strings.Contains(b.String(), "slow database query") {
		t.Fatal(b.String())
	}
	if _, ok := g.LogMode(gl.Info).(gorm.ParamsFilter); !ok {
		t.Fatal("LogMode dropped ParamsFilter")
	}
}

func TestDiagnosticTemplates(t *testing.T) {
	var b bytes.Buffer
	l, err := log.New(log.Config{Service: "db", Output: &b})
	if err != nil {
		t.Fatal(err)
	}
	g := adapter.New(l, adapter.Config{Level: gl.Info})
	g.Info(t.Context(), "info %s", "CANARY")
	g.Warn(t.Context(), "warn %s", "CANARY")
	g.Error(t.Context(), "error %s", "CANARY")
	g.LogMode(gl.Silent).Error(t.Context(), "CANARY")
	if strings.Contains(b.String(), "CANARY") || l.Stats().Written != 3 {
		t.Fatal(b.String())
	}
}

func TestWrappedNilRecordCheck(t *testing.T) {
	var b bytes.Buffer
	l, err := log.New(log.Config{Service: "db", Output: &b})
	if err != nil {
		t.Fatal(err)
	}
	a := adapter.New(l, adapter.Config{IgnoreRecordNotFound: true})
	var path *os.PathError
	a.Trace(t.Context(), time.Now(), func() (string, int64) { return "", -1 }, path)
	if !strings.Contains(b.String(), `"error_code":"unknown"`) {
		t.Fatal(b.String())
	}
}
