package log

import (
	"context"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// Logger is safe for concurrent use. Derivatives share level, sampling and counters.
type Logger struct {
	z             *zap.Logger
	state         *shared
	bound         map[string]struct{}
	prefix        string
	contextFields []Field
}

type shared struct {
	gate         sync.RWMutex
	closed       atomic.Bool
	late         atomic.Uint64
	mirrorErrors atomic.Uint64
	level        zap.AtomicLevel
	config       Config
	contextKeys  []string
	redact       map[string]struct{}
	sampledOut   atomic.Uint64
	rejected     atomic.Uint64
	redacted     atomic.Uint64
	hookErrors   atomic.Uint64
	outputs      *outputs
}

// New builds a logger without installing process-wide defaults.
func New(c Config) (*Logger, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	c = c.clone()
	if c.Level == "" {
		c.Level = "info"
	}
	if c.Format == "" {
		c.Format = "json"
	}
	level, _ := parseLevel(c.Level)
	out, err := newOutputs(c)
	if err != nil {
		return nil, err
	}
	s := &shared{
		level:       zap.NewAtomicLevelAt(level),
		config:      c,
		contextKeys: slices.Sorted(maps.Keys(c.ContextFields)),
		redact:      make(map[string]struct{}, len(c.RedactKeys)),
		outputs:     out,
	}
	for _, key := range c.RedactKeys {
		s.redact[normalize(key)] = struct{}{}
	}

	enc := zap.NewProductionEncoderConfig()
	enc.TimeKey = "time"
	enc.EncodeTime = func(t time.Time, e zapcore.PrimitiveArrayEncoder) {
		zapcore.RFC3339NanoTimeEncoder(t.UTC(), e)
	}
	enc.EncodeLevel = zapcore.CapitalLevelEncoder
	makeEncoder := zapcore.NewJSONEncoder
	if c.Format == "console" {
		makeEncoder = zapcore.NewConsoleEncoder
		if c.EnableColor {
			enc.EncodeLevel = zapcore.CapitalColorLevelEncoder
		}
	}

	low := zapcore.NewCore(makeEncoder(enc), s.outputs.low(), zap.LevelEnablerFunc(func(l zapcore.Level) bool {
		return l < zap.WarnLevel && s.level.Enabled(l)
	}))
	if cfg := c.Sampling; cfg.active() {
		low = zapcore.NewSamplerWithOptions(low, cfg.Tick, cfg.Initial, cfg.Thereafter,
			zapcore.SamplerHook(func(_ zapcore.Entry, d zapcore.SamplingDecision) {
				if d&zapcore.LogDropped != 0 {
					s.sampledOut.Add(1)
				}
			}))
	}
	high := zapcore.NewCore(makeEncoder(enc), s.outputs.high(), zap.LevelEnablerFunc(func(l zapcore.Level) bool {
		return l >= zap.WarnLevel && s.level.Enabled(l)
	}))
	// Keep raw writer errors out of stderr. Failures are counted at the sink.
	core := zapcore.NewTee(low, high)
	if c.Mirror != nil {
		core = mirroredCore{core, c.Mirror, &s.mirrorErrors}
	}
	z := zap.New(core, zap.WithCaller(c.AddCaller), zap.AddCallerSkip(2),
		zap.ErrorOutput(zapcore.AddSync(io.Discard)),
		zap.Fields(zap.String("service", c.Service), zap.Int("schema_version", 1)))
	if c.StacktraceLevel != "" && c.StacktraceLevel != "off" {
		stack, _ := parseLevel(c.StacktraceLevel)
		z = z.WithOptions(zap.AddStacktrace(stack))
	}
	if len(c.Hooks) > 0 {
		z = z.WithOptions(zap.Hooks(func(entry zapcore.Entry) error {
			for _, hook := range c.Hooks {
				if err := hook(entry); err != nil {
					s.hookErrors.Add(1)
				}
			}
			return nil
		}))
	}
	return &Logger{z: z, state: s}, nil
}

// SetLevel updates this logger and all derivatives. Invalid input leaves the level unchanged.
func (l *Logger) SetLevel(level string) error {
	v, err := parseLevel(level)
	if err != nil {
		return err
	}
	l.state.level.SetLevel(v)
	return nil
}

// Enabled reports whether the level passes the threshold, before sampling.
func (l *Logger) Enabled(level zapcore.Level) bool {
	return !l.state.closed.Load() && l.state.level.Enabled(level)
}

// Stats is a snapshot of per-instance counters, including child loggers.
type Stats struct {
	Written, WriteErrors, SampledOut, HookErrors uint64
	RejectedFields, RedactedFields               uint64
	MirrorErrors, LateWrites                     uint64
}

// Stats returns counts since New. A failed or short write is counted once.
func (l *Logger) Stats() Stats {
	s := l.state
	return Stats{
		Written:        s.outputs.written.Load(),
		MirrorErrors:   s.mirrorErrors.Load(),
		LateWrites:     s.late.Load(),
		HookErrors:     s.hookErrors.Load(),
		WriteErrors:    s.outputs.failures.Load(),
		SampledOut:     s.sampledOut.Load(),
		RejectedFields: s.rejected.Load(),
		RedactedFields: s.redacted.Load(),
	}
}

// Sync flushes writers that implement Sync, excluding stdout and stderr.
// Call it after producers have stopped. It does not call Flush or Close.
func (l *Logger) Sync() error { return l.state.flush(false) }

// With returns a child with pre-bound structured fields. Earlier keys win.
func (l *Logger) With(fields ...Field) *Logger {
	clean, prefix := l.filter(fields)
	if len(clean) == 0 && prefix == l.prefix {
		return l
	}
	child := *l
	child.prefix = prefix
	if len(clean) != 0 {
		child.bound = make(map[string]struct{}, len(l.bound)+len(clean))
		maps.Copy(child.bound, l.bound)
		for _, f := range clean {
			child.bound[f.Key] = struct{}{}
		}
		child.z = l.z.With(clean...)
	}
	return &child
}

// WithContext snapshots the supplied context without retaining it. Rebinding
// replaces the snapshot instead of permanently attaching old span identifiers.
func (l *Logger) WithContext(ctx context.Context) *Logger {
	if ctx == nil || len(l.state.contextKeys) == 0 {
		return l
	}
	child := *l
	child.contextFields = l.state.extract(ctx, nil)
	return &child
}

func (s *shared) extract(ctx context.Context, fields []Field) []Field {
	for _, k := range s.contextKeys {
		v := s.config.ContextFields[k](ctx)
		if v == "" {
			continue
		}
		if s.sensitive(k) {
			s.redacted.Add(1)
			v = "[REDACTED]"
		}
		fields = append(fields, zap.String(k, v))
	}
	return fields
}

// Close drains accepted writes (including hooks and mirror) and closes only
// files owned by this instance. Stop producers before calling it.
func (l *Logger) Close() error { return l.state.flush(true) }

func (s *shared) flush(closeFiles bool) error {
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.closed.Load() {
		return nil
	}
	if closeFiles {
		s.closed.Store(true)
	}
	return s.outputs.flush(closeFiles)
}

// Hold a read lease until the complete fanout has finished. Close waits for
// these readers, while independent output routes can proceed concurrently.
func (s *shared) enter(level zapcore.Level) bool {
	if !s.level.Enabled(level) {
		return false
	}
	s.gate.RLock()
	if s.closed.Load() {
		s.gate.RUnlock()
		s.late.Add(1)
		s.outputs.failures.Add(1)
		return false
	}
	return true
}

// Zap consumes fields synchronously. Reuse a small, bounded scratch buffer
// when joining a request snapshot and event fields. Never pool their contents.
var joinedFields = sync.Pool{New: func() any { return new([8]Field) }}

func (l *Logger) emit(ce *zapcore.CheckedEntry, fields []Field) {
	clean, _ := l.filter(fields)
	switch {
	case len(l.contextFields) == 0:
		ce.Write(clean...)
	case len(clean) == 0:
		ce.Write(l.contextFields...)
	case len(clean)+len(l.contextFields) <= 8:
		buf := joinedFields.Get().(*[8]Field)
		all := append(buf[:0], l.contextFields...)
		all = append(all, clean...)
		ce.Write(all...)
		clear(all)
		joinedFields.Put(buf)
	default:
		all := make([]Field, 0, len(l.contextFields)+len(clean))
		all = append(all, l.contextFields...)
		ce.Write(append(all, clean...)...)
	}
}

// Config returns an independent configuration snapshot with the current level.
// Injected writers, callbacks and their captured state are shared.
func (l *Logger) Config() Config {
	c := l.state.config.clone()
	c.Level = l.state.level.Level().String()
	return c
}

// Named returns a child with a dot-separated Zap logger name.
func (l *Logger) Named(name string) *Logger {
	child := *l
	child.z = l.z.Named(strings.TrimSpace(name))
	return &child
}

// AddCallerSkip accounts for additional logging wrappers.
func (l *Logger) AddCallerSkip(n int) *Logger {
	if n <= 0 {
		return l
	}
	child := *l
	child.z = l.z.WithOptions(zap.AddCallerSkip(n))
	return &child
}

// Field is a typed Zap attribute.
type Field = zap.Field

// write is one stack frame below every typed package and instance entrypoint.
func (l *Logger) write(level zapcore.Level, msg string, fields []Field) {
	if !l.state.enter(level) {
		return
	}
	defer l.state.gate.RUnlock()
	if ce := l.z.Check(level, msg); ce != nil {
		l.emit(ce, fields)
	}
}

// Debug records a structured debug event.
func (l *Logger) Debug(msg string, fields ...Field) { l.write(zap.DebugLevel, msg, fields) }

// Info records a structured info event.
func (l *Logger) Info(msg string, fields ...Field) { l.write(zap.InfoLevel, msg, fields) }

// Warn records a structured warn event.
func (l *Logger) Warn(msg string, fields ...Field) { l.write(zap.WarnLevel, msg, fields) }

// Error records a structured error event.
func (l *Logger) Error(msg string, fields ...Field) { l.write(zap.ErrorLevel, msg, fields) }
