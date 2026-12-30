package health_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/norastack/gobase/app"
	apphealth "github.com/norastack/gobase/app/health"
	"github.com/spf13/cobra"
)

func TestDrainBeforeDependencyCleanup(t *testing.T) {
	h := apphealth.New()
	client := &http.Client{Timeout: time.Second}
	defer client.CloseIdleConnections()
	status := func(path string) int {
		res, err := client.Get("http://" + h.Server().Addr() + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	checked := false
	cmd, err := app.New(app.Config{Use: "probe", Options: h, Lifecycle: []app.Lifecycle{h, app.Hook{
		OnStop: func(context.Context) error {
			checked = true
			if status("/readyz") != 503 || status("/livez") != 200 {
				t.Error("expected draining, live server")
			}
			return nil
		},
	}}, RunE: func(*cobra.Command, []string) error {
		h.Server().SetReady(true)
		if status("/readyz") != 200 {
			t.Fatal("not ready")
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	cmd.SetArgs([]string{"--health.check-address=127.0.0.1:0", "--health.timeout=300ms", "--health.cache-ttl=2s"})
	if err := cmd.Execute(); err != nil || !checked || h.Config.Timeout != 300*time.Millisecond {
		t.Fatal(err, h.Config)
	}
	select {
	case <-h.Server().Done():
	default:
		t.Fatal("listener not stopped")
	}
}

func TestBindFailureRollsBack(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := ln.Close(); err != nil {
			t.Error(err)
		}
	}()
	h := apphealth.New()
	h.Config.Address = ln.Addr().String()
	stopped := false
	cmd, err := app.New(app.Config{Use: "test", Lifecycle: []app.Lifecycle{
		app.Hook{OnStop: func(context.Context) error { stopped = true; return nil }}, h,
	}, RunE: func(*cobra.Command, []string) error { t.Fatal("ran"); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	cmd.SetArgs([]string{})
	var op *net.OpError
	if err := cmd.Execute(); !errors.As(err, &op) || !stopped || h.Server() != nil {
		t.Fatal(err, stopped)
	}
}

func TestFailedStartupReleasesPort(t *testing.T) {
	h := apphealth.New()
	sentinel := errors.New("not running")
	cmd, err := app.New(app.Config{Use: "test", Lifecycle: []app.Lifecycle{h}, BeforeRun: func(*cobra.Command, []string) error { return sentinel }, RunE: func(*cobra.Command, []string) error { t.Fatal("ran"); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", h.Server().Addr())
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
}
