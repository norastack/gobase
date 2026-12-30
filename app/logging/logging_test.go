package logging_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/norastack/gobase/app"
	"github.com/norastack/gobase/app/logging"
	"github.com/norastack/gobase/log"
	"github.com/spf13/cobra"
)

type output struct {
	bytes.Buffer
	syncs int
}

func (w *output) Sync() error { w.syncs++; return nil }

func TestLoggerLifecycle(t *testing.T) {
	original := log.Default()
	var out output
	component := logging.New("worker")
	component.Config.Output = &out
	component.Global = true
	component.StartupVersion = "test"
	failure := errors.New("start failed")
	cmd, err := app.New(app.Config{
		Use: "worker", Options: component, Lifecycle: []app.Lifecycle{component, app.Hook{
			OnStart: func(ctx context.Context) error {
				if component.Logger() != log.Default() {
					t.Fatal("logger missing")
				}
				log.Debugw("worker starting", "token", "CANARY")
				return failure
			},
		}},
		RunE: func(*cobra.Command, []string) error { t.Fatal("ran after failure"); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd.SetArgs([]string{"--log.level=debug"})
	if err := cmd.Execute(); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if component.Logger() != nil || log.Default() != original || out.syncs != 1 {
		t.Fatal("logger was not restored and closed")
	}
	if strings.Contains(out.String(), "CANARY") || !strings.Contains(out.String(), "worker starting") || !strings.Contains(out.String(), "application started") {
		t.Fatal(out.String())
	}
	if err := component.Stop(t.Context()); err != nil || out.syncs != 1 {
		t.Fatal(err, out.syncs)
	}
}

func TestIsolatedLogger(t *testing.T) {
	component := logging.New("worker")
	component.Config.Output = &bytes.Buffer{}
	if err := component.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if log.Default() == component.Logger() {
		t.Fatal("replaced default")
	}
	if err := component.Start(t.Context()); err == nil {
		t.Fatal("started twice")
	}
	if err := component.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	component.Config.Level = "invalid"
	if err := component.Start(t.Context()); err == nil {
		t.Fatal("bad level")
	}
}
