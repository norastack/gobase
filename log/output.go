package log

import (
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"sync"
	"sync/atomic"

	"go.uber.org/zap/zapcore"
)

// Each route has its own write lock unless the caller shares a writer.
type outputs struct {
	lowSink, highSink zapcore.WriteSyncer
	normal, priority  io.Writer
	owned             []*os.File

	written, failures atomic.Uint64
}

func newOutputs(c Config) (*outputs, error) {
	o := &outputs{}
	var err error
	o.normal, err = o.open(c.Output, c.OutputPaths)
	if err == nil {
		o.priority, err = o.open(c.HighPriorityOutput, c.HighPriorityOutputPaths)
	}
	if err != nil {
		for _, f := range o.owned {
			err = errors.Join(err, f.Close())
		}
		return nil, err
	}
	if o.normal == nil {
		o.normal = os.Stdout
		if o.priority == nil {
			o.priority = os.Stderr
		}
	}
	lowLock, highLock := new(sync.Mutex), new(sync.Mutex)
	if o.priority != nil && reflect.TypeOf(o.normal) == reflect.TypeOf(o.priority) {
		if !reflect.ValueOf(o.normal).Comparable() || !reflect.ValueOf(o.priority).Comparable() {
			// Two values of the same non-comparable writer type could alias.
			highLock = lowLock
		} else if o.normal == o.priority {
			o.priority = nil // share the route and sync it just once
		}
	}
	o.lowSink = zapcore.AddSync(sink{o, o.normal, lowLock})
	o.highSink = o.lowSink
	if o.priority != nil {
		o.highSink = zapcore.AddSync(sink{o, o.priority, highLock})
	}
	return o, nil
}

func (o *outputs) open(w io.Writer, paths []string) (io.Writer, error) {
	if len(paths) == 0 {
		return w, nil
	}
	targets := make([]zapcore.WriteSyncer, 0, len(paths))
	for _, p := range paths {
		var f *os.File
		switch p {
		case "stdout":
			f = os.Stdout
		case "stderr":
			f = os.Stderr
		default:
			var err error
			f, err = os.OpenFile(p, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
			if err != nil {
				return nil, fmt.Errorf("log: open output: %w", err)
			}
			o.owned = append(o.owned, f)
		}
		targets = append(targets, fileTarget{f})
	}
	return zapcore.NewMultiWriteSyncer(targets...), nil
}

// Avoid fsync on terminals and pipes attached to standard streams.
type fileTarget struct{ *os.File }

func (f fileTarget) Sync() error { return syncWriter(f.File) }

func (o *outputs) low() zapcore.WriteSyncer  { return o.lowSink }
func (o *outputs) high() zapcore.WriteSyncer { return o.highSink }

type sink struct {
	outputs *outputs
	w       io.Writer
	mu      *sync.Mutex
}

func (s sink) Write(p []byte) (int, error) {
	o := s.outputs
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.w.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		o.failures.Add(1)
	} else {
		o.written.Add(1)
	}
	return n, err
}

func (o *outputs) flush(closeFiles bool) error {
	err := errors.Join(syncWriter(o.normal), syncWriter(o.priority))
	if closeFiles {
		for _, f := range o.owned {
			err = errors.Join(err, f.Close())
		}
	}
	return err
}

func syncWriter(w io.Writer) error {
	if s, ok := w.(interface{ Sync() error }); ok && w != os.Stdout && w != os.Stderr {
		return s.Sync()
	}
	return nil
}
