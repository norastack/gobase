package log

import (
	"go.uber.org/zap/zapcore"
	"sync/atomic"
)

// Register a forwarding core only on entries accepted by the primary sampler.
// A separate checked entry gives mirror failures their own diagnostic sink.
type mirroredCore struct {
	zapcore.Core
	mirror   zapcore.Core
	failures *atomic.Uint64
}

func (m mirroredCore) With(fields []zapcore.Field) zapcore.Core {
	return mirroredCore{m.Core.With(fields), m.mirror.With(fields), m.failures}
}
func (m mirroredCore) Check(e zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	accepted := m.Core.Check(e, ce)
	if accepted == nil {
		return nil
	}
	return accepted.AddCore(e, m)
}
func (m mirroredCore) Write(e zapcore.Entry, fields []zapcore.Field) error {
	if entry := m.mirror.Check(e, nil); entry != nil {
		entry.ErrorOutput = mirrorDiagnostics{m.failures}
		entry.Write(fields...)
	}
	return nil
}

type mirrorDiagnostics struct{ failures *atomic.Uint64 }

func (d mirrorDiagnostics) Write(p []byte) (int, error) { d.failures.Add(1); return len(p), nil }
func (mirrorDiagnostics) Sync() error                   { return nil }
