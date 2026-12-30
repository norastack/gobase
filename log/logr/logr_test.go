package logr_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/norastack/gobase/log"
	adapter "github.com/norastack/gobase/log/logr"
)

func TestVerbosityAndName(t *testing.T) {
	var b bytes.Buffer
	l, err := log.New(log.Config{Service: "svc", Output: &b})
	if err != nil {
		t.Fatal(err)
	}
	r := adapter.New(l).WithName("controller").WithValues("api_key", "CANARY")
	if r.V(1).Enabled() {
		t.Fatal("enabled verbose info")
	}
	if err := l.SetLevel("debug"); err != nil {
		t.Fatal(err)
	}
	if !r.V(4).Enabled() || r.V(5).Enabled() {
		t.Fatal("bad debug range")
	}
	r.V(4).Info("list")
	r.Error(context.Canceled, "failed")
	if strings.Contains(b.String(), "CANARY") || strings.Count(b.String(), "controller") != 2 || !strings.Contains(b.String(), "canceled") {
		t.Fatal(b.String())
	}
}
