package log

import (
	"context"
	stdlog "log"
	"log/slog"
	"runtime"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// Slog returns a standard logger sharing this instance's policy and counters.
// Groups are flattened with dots. Resolving LogValuers is opt-in.
func (l *Logger) Slog() *slog.Logger { return slog.New(&handler{logger: l}) }

// StdLog adapts the standard library's unstructured log.Logger at a fixed level.
func (l *Logger) StdLog(level slog.Level) *stdlog.Logger {
	return slog.NewLogLogger(l.Slog().Handler(), level)
}

type handler struct {
	logger *Logger
	prefix string
}

func slogLevel(l slog.Level) zapcore.Level {
	switch {
	case l >= slog.LevelError:
		return zap.ErrorLevel
	case l >= slog.LevelWarn:
		return zap.WarnLevel
	case l >= slog.LevelInfo:
		return zap.InfoLevel
	default:
		return zap.DebugLevel
	}
}

func (h *handler) Enabled(_ context.Context, level slog.Level) bool {
	// logr maps V(n) to -n. Do not enable arbitrary verbosity at debug.
	return level >= slog.LevelDebug && h.logger.Enabled(slogLevel(level))
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &handler{logger: h.logger, prefix: h.prefix + name + "."}
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	var fields []Field
	for _, a := range attrs {
		fields = h.appendAttr(fields, h.prefix, a)
	}
	return &handler{logger: h.logger.With(fields...), prefix: h.prefix}
}

func (h *handler) appendAttr(fields []Field, prefix string, a slog.Attr) []Field {
	if a.Equal(slog.Attr{}) {
		return fields
	}
	key := prefix + a.Key
	if key == "logger" {
		key = "logger_name"
	} // logr.WithName passes this as an attribute.
	if a.Value.Kind() == slog.KindLogValuer {
		// Resolve only explicitly trusted values and never evaluate a protected key.
		if !h.logger.state.config.ResolveLogValuers || h.logger.state.sensitive(h.logger.prefix+key) {
			return append(fields, zap.Reflect(key, nil))
		}
		a.Value = a.Value.Resolve()
	}
	if a.Value.Kind() == slog.KindGroup {
		if a.Key != "" {
			prefix = key + "."
		}
		for _, child := range a.Value.Group() {
			fields = h.appendAttr(fields, prefix, child)
		}
		return fields
	}
	if a.Key == "!BADKEY" || a.Key == "" {
		h.logger.state.rejected.Add(1)
		return fields
	}
	if err, ok := a.Value.Any().(error); ok && (a.Key == "err" || a.Key == "error") && !h.logger.state.sensitive(key) {
		for _, f := range ErrorFields(err) {
			f.Key = prefix + f.Key
			fields = append(fields, f)
		}
		return fields
	}
	return append(fields, zap.Any(key, a.Value.Any()))
}

func (h *handler) Handle(ctx context.Context, r slog.Record) error {
	if !h.Enabled(ctx, r.Level) {
		return nil
	}
	l := h.logger
	if !l.state.enter(slogLevel(r.Level)) {
		return nil
	}
	defer l.state.gate.RUnlock()
	ce := l.z.Check(slogLevel(r.Level), r.Message)
	if ce == nil {
		return nil
	}
	ce.Time = r.Time
	if l.state.config.AddCaller {
		ce.Caller = zapcore.EntryCaller{}
		if r.PC != 0 {
			frame, _ := runtime.CallersFrames([]uintptr{r.PC}).Next()
			ce.Caller = zapcore.EntryCaller{Defined: frame.File != "", PC: frame.PC, File: frame.File, Line: frame.Line, Function: frame.Function}
		}
	}
	fields := make([]Field, 0, r.NumAttrs()+len(l.state.contextKeys))
	r.Attrs(func(a slog.Attr) bool { fields = h.appendAttr(fields, h.prefix, a); return true })
	clean, _ := l.filter(fields)
	n := len(clean)
	if ctx != nil {
		clean = l.state.extract(ctx, clean)
	}
	// Plain slog.Info and logr may supply a background context. Keep the
	// bound snapshot as fallback only where the caller supplied no value.
	for _, bound := range l.contextFields {
		present := false
		for _, current := range clean[n:] {
			if current.Key == bound.Key {
				present = true
				break
			}
		}
		if !present {
			clean = append(clean, bound)
		}
	}
	ce.Write(clean...)
	return nil
}
