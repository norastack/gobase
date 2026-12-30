package log

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"syscall"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// CodedError supplies a public, stable error identifier. LogCode must never
// contain user input. The logger never prints the underlying Error string.
type CodedError interface {
	error
	LogCode() string
}

// ErrorFields classifies an error without formatting it. Wrapped errors retain
// their public code. Use these fields with typed methods as well as adapters.
func ErrorFields(err error) []Field {
	if err == nil {
		return nil
	}
	return []Field{zap.String("error_type", fmt.Sprintf("%T", err)), zap.String("error_code", classify(err))}
}

// Wrapped nil pointers can panic inside third-party Unwrap, Is, As or
// LogCode methods. Fail closed at this boundary, without formatting the panic.
func classify(err error) (code string) {
	code = "unknown"
	v := reflect.ValueOf(err)
	if v.Kind() == reflect.Pointer && v.IsNil() {
		return code
	}
	defer func() {
		if recover() != nil {
			code = "unknown"
		}
	}()
	var coded CodedError
	switch {
	case errors.As(err, &coded):
		if k := coded.LogCode(); validKey(k) && len(k) <= 64 {
			code = k
		}
	case errors.Is(err, context.Canceled):
		code = "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		code = "deadline_exceeded"
	case errors.Is(err, syscall.ECONNREFUSED):
		code = "connection_refused"
	case errors.Is(err, os.ErrPermission):
		code = "permission_denied"
	case errors.Is(err, os.ErrNotExist):
		code = "not_found"
	case errors.Is(err, io.EOF):
		code = "eof"
	}
	return code
}

// Parse pairs before passing them to Zap. In particular, Zap's sugar can
// print invalid pairs in its own diagnostics, bypassing our field policy.
func (l *Logger) writew(level zapcore.Level, err error, msg string, kv []any) {
	if !l.state.enter(level) {
		return
	}
	defer l.state.gate.RUnlock()
	ce := l.z.Check(level, msg)
	if ce == nil {
		return
	}
	capacity := len(kv)/2 + len(l.contextFields)
	if err != nil {
		capacity += 2
	}
	fields := make([]Field, 0, capacity)
	for len(kv) >= 2 {
		k, ok := kv[0].(string)
		v := kv[1]
		kv = kv[2:]
		if !ok {
			l.state.rejected.Add(1)
			continue
		}
		if e, ok := v.(error); ok && (k == "error" || k == "err") && !l.state.sensitive(k) {
			if err == nil {
				err = e
			}
			continue
		}
		fields = append(fields, zap.Any(k, v))
	}
	if len(kv) > 0 {
		l.state.rejected.Add(1)
	}
	fields = append(fields, ErrorFields(err)...)
	clean, _ := l.filter(fields)
	// These fields are owned by this call; reuse their capacity.
	ce.Write(append(clean, l.contextFields...)...)
}

// Debugw records pairs at debug level.
func (l *Logger) Debugw(msg string, kv ...any) { l.writew(zap.DebugLevel, nil, msg, kv) }

// Infow records pairs at info level.
func (l *Logger) Infow(msg string, kv ...any) { l.writew(zap.InfoLevel, nil, msg, kv) }

// Warnw records pairs at warn level.
func (l *Logger) Warnw(msg string, kv ...any) { l.writew(zap.WarnLevel, nil, msg, kv) }

// Errorw records pairs with a classified error.
func (l *Logger) Errorw(err error, msg string, kv ...any) { l.writew(zap.ErrorLevel, err, msg, kv) }

// Debugw records pairs on Default.
func Debugw(msg string, kv ...any) { Default().writew(zap.DebugLevel, nil, msg, kv) }

// Infow records pairs on Default.
func Infow(msg string, kv ...any) { Default().writew(zap.InfoLevel, nil, msg, kv) }

// Warnw records pairs on Default.
func Warnw(msg string, kv ...any) { Default().writew(zap.WarnLevel, nil, msg, kv) }

// Errorw records pairs with a classified error on Default.
func Errorw(err error, msg string, kv ...any) { Default().writew(zap.ErrorLevel, err, msg, kv) }

// Formatted messages accept public scalar arguments only. Avoid invoking
// user-defined String, Format or Error methods on untrusted objects.
func (l *Logger) writef(level zapcore.Level, format string, args []any) {
	if !l.state.enter(level) {
		return
	}
	defer l.state.gate.RUnlock()

	var safe []any
	for i, arg := range args {
		switch arg.(type) {
		case nil, string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
			continue
		}
		if safe == nil {
			safe = append([]any(nil), args...)
		}
		safe[i] = "[REDACTED]"
		l.state.redacted.Add(1)
	}
	if safe != nil {
		args = safe
	}
	if ce := l.z.Check(level, fmt.Sprintf(format, args...)); ce != nil {
		l.emit(ce, nil)
	}
}

// Debugf formats public scalar arguments at debug level.
func (l *Logger) Debugf(format string, args ...any) { l.writef(zap.DebugLevel, format, args) }

// Infof formats public scalar arguments at info level.
func (l *Logger) Infof(format string, args ...any) { l.writef(zap.InfoLevel, format, args) }

// Warnf formats public scalar arguments at warn level.
func (l *Logger) Warnf(format string, args ...any) { l.writef(zap.WarnLevel, format, args) }

// Errorf formats public scalar arguments at error level.
func (l *Logger) Errorf(format string, args ...any) { l.writef(zap.ErrorLevel, format, args) }

// Debugf formats public scalar arguments at debug level.
func Debugf(format string, args ...any) { Default().writef(zap.DebugLevel, format, args) }

// Infof formats public scalar arguments at info level.
func Infof(format string, args ...any) { Default().writef(zap.InfoLevel, format, args) }

// Warnf formats public scalar arguments at warn level.
func Warnf(format string, args ...any) { Default().writef(zap.WarnLevel, format, args) }

// Errorf formats public scalar arguments at error level.
func Errorf(format string, args ...any) { Default().writef(zap.ErrorLevel, format, args) }
