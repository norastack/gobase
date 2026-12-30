// Package klog connects Kubernetes logging to a gobase logger.
package klog

import (
	"bytes"
	"flag"
	"sync"

	"github.com/norastack/gobase/log"
	"github.com/norastack/gobase/log/logr"
	"k8s.io/klog/v2"
)

// Install changes process-wide klog settings. Call once at startup, only when
// the application owns klog. After producers stop, invoke the returned restore
// function. klog's own verbosity flags continue to apply to klog.V calls.
func Install(l *log.Logger) func() {
	previous := klog.CaptureState()
	// The unstructured logr fallback converts Warning to Info. Request the
	// original klog header for this bridge only. Restore also resets skip_headers.
	fs := flag.NewFlagSet("klog-bridge", flag.ContinueOnError)
	klog.InitFlags(fs)
	if err := fs.Set("skip_headers", "false"); err != nil {
		panic(err)
	}
	klog.SetLoggerWithOptions(logr.New(l), klog.ContextualLogger(true),
		klog.WriteKlogBuffer(func(data []byte) { writeBuffer(l, data) }),
		klog.FlushLogger(func() { _ = l.Sync() }))
	return sync.OnceFunc(previous.Restore)
}

// klog v2 sends Lmmdd hh:mm:ss.uuuuuu thread file:line] message.
// Never infer severity from the application's message.
func writeBuffer(l *log.Logger, data []byte) {
	data = bytes.TrimSuffix(data, []byte{'\n'})
	if len(data) < 30 || data[5] != ' ' || data[8] != ':' || data[11] != ':' || data[14] != '.' {
		l.Warn(string(data))
		return
	}
	source, msg, ok := bytes.Cut(data[30:], []byte("] "))
	if !ok {
		l.Warn(string(data))
		return
	}
	switch data[0] {
	case 'I':
		l.Infow(string(msg), "klog_source", string(source))
	case 'W':
		l.Warnw(string(msg), "klog_source", string(source))
	default:
		l.Errorw(nil, string(msg), "klog_source", string(source))
	}
}
