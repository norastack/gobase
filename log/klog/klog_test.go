package klog_test

import (
	"bytes"
	"flag"
	"strings"
	"testing"
	"time"

	"github.com/norastack/gobase/log"
	adapter "github.com/norastack/gobase/log/klog"
	"k8s.io/klog/v2"
)

func TestInstall(t *testing.T) {
	var b bytes.Buffer
	l, err := log.New(log.Config{Service: "control", Output: &b, Level: "debug"})
	if err != nil {
		t.Fatal(err)
	}
	restore := adapter.Install(l)
	defer restore()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	klog.InitFlags(fs)
	if err := fs.Set("v", "0"); err != nil {
		t.Fatal(err)
	}
	klog.V(4).InfoS("hidden")
	if err := fs.Set("v", "4"); err != nil {
		t.Fatal(err)
	}
	klog.V(4).InfoS("verbose", "token", "CANARY")
	klog.InfoS("started", "attempt", 3)
	klog.Flush()
	if strings.Contains(b.String(), "hidden") || strings.Contains(b.String(), "CANARY") || !strings.Contains(b.String(), "verbose") || l.Stats().Written != 2 {
		t.Fatal(b.String())
	}
	restore()
}

func TestWarningPreservesLevel(t *testing.T) {
	var b bytes.Buffer
	l, err := log.New(log.Config{Service: "svc", Output: &b, Sampling: &log.SamplingConfig{Tick: time.Hour, Initial: 1}})
	if err != nil {
		t.Fatal(err)
	}
	previous := klog.CaptureState()
	defer previous.Restore()
	flags := flag.NewFlagSet("headers", flag.ContinueOnError)
	klog.InitFlags(flags)
	if err := flags.Set("skip_headers", "true"); err != nil {
		t.Fatal(err)
	}
	restore := adapter.Install(l)
	defer restore()
	klog.Info("W0000 not a header")
	klog.Warning("repeat")
	klog.Warning("repeat")
	if err := l.SetLevel("warn"); err != nil {
		t.Fatal(err)
	}
	klog.Warningf("formatted %d", 2)
	klog.Warningln("another")
	klog.InfoS("hidden")
	klog.ErrorS(nil, "failure")
	if strings.Count(b.String(), `"level":"WARN"`) != 4 || strings.Contains(b.String(), "hidden") || l.Stats().Written != 6 {
		t.Fatal(b.String())
	}
	restore()
	if flags.Lookup("skip_headers").Value.String() != "true" {
		t.Error("skip_headers not restored")
	}
}
