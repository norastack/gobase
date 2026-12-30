package log

import (
	"context"
	"sync/atomic"

	"go.uber.org/zap"
)

type installation struct {
	logger *Logger
	owned  bool
}

var current atomic.Pointer[installation]

func init() {
	l, err := New(NewConfig("default"))
	if err != nil {
		panic(err)
	}
	current.Store(&installation{logger: l})
}

// Default is the current process logger. A previously returned pointer does
// not follow later replacements.
func Default() *Logger { return current.Load().logger }

// RetireError means Init installed the new default, but the previous
// logger could not flush or close. Do not retry installation blindly.
type RetireError struct{ Err error }

func (e *RetireError) Error() string {
	return "log: default installed, failed to retire previous logger"
}
func (e *RetireError) Unwrap() error { return e.Err }

// Init installs a fully validated logger and retires the previous Init-owned
// instance. Call during startup or after draining producers. A construction
// failure leaves the previous default untouched.
func Init(c Config) error {
	l, err := New(c)
	if err != nil {
		return err
	}
	previous := current.Swap(&installation{logger: l, owned: true})
	if previous.owned {
		if err := previous.logger.Close(); err != nil {
			return &RetireError{Err: err}
		}
	}
	return nil
}

// SetDefault installs l without closing either instance. The caller receives
// ownership of the old default, and remains responsible for l.
func SetDefault(l *Logger) *Logger {
	if l == nil {
		panic("log: nil default logger")
	}
	return current.Swap(&installation{logger: l}).logger
}

// Sync flushes the default logger.
func Sync() error { return Default().Sync() }

// Close closes the default logger after producers stop.
func Close() error { return Default().Close() }

// SetLevel changes the default logger threshold.
func SetLevel(level string) error { return Default().SetLevel(level) }

// With binds structured fields to a child of the default logger.
func With(fields ...Field) *Logger { return Default().With(fields...) }

// Named returns a named child of the default logger.
func Named(name string) *Logger { return Default().Named(name) }

// AddCallerSkip adjusts the default caller depth for a wrapper.
func AddCallerSkip(n int) *Logger { return Default().AddCallerSkip(n) }

type loggerKey struct{}

// NewContext stores a logger for lookup by FromContext.
func NewContext(ctx context.Context, l *Logger) context.Context {
	if l == nil {
		panic("log: nil context logger")
	}
	return context.WithValue(ctx, loggerKey{}, l)
}

// FromContext returns the stored logger or Default. It does not extract fields.
func FromContext(ctx context.Context) *Logger {
	if ctx != nil {
		if l, ok := ctx.Value(loggerKey{}).(*Logger); ok {
			return l
		}
	}
	return Default()
}

// W extracts request fields from ctx on its stored logger or Default.
func W(ctx context.Context) *Logger { return FromContext(ctx).WithContext(ctx) }

// W is shorthand for WithContext on a specific instance.
func (l *Logger) W(ctx context.Context) *Logger { return l.WithContext(ctx) }

// Debug records a structured debug event.
func Debug(msg string, fields ...Field) { Default().write(zap.DebugLevel, msg, fields) }

// Info records a structured info event.
func Info(msg string, fields ...Field) { Default().write(zap.InfoLevel, msg, fields) }

// Warn records a structured warning.
func Warn(msg string, fields ...Field) { Default().write(zap.WarnLevel, msg, fields) }

// Error records a failure without terminating the process.
func Error(msg string, fields ...Field) { Default().write(zap.ErrorLevel, msg, fields) }
