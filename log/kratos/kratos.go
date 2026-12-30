// Package kratos adapts Kratos key/value events without changing its global logger.
package kratos

import (
	"context"
	"errors"

	klog "github.com/go-kratos/kratos/v2/log"
	"github.com/norastack/gobase/log"
)

// A private prefix lets Kratos's WithContext supply the call context. Do not
// interpret a user-provided string key as a context or a replacement logger.
type contextKey struct{}
type adapter struct{ logger *log.Logger }

// New returns an adapter for Kratos servers and log.Helper.
func New(l *log.Logger) klog.Logger {
	return klog.With(adapter{l.AddCallerSkip(2)}, contextKey{}, klog.Valuer(func(ctx context.Context) any { return ctx }))
}

func (a adapter) Log(level klog.Level, kv ...any) error {
	l := a.logger
	if len(kv) >= 2 && kv[0] == (contextKey{}) {
		ctx, _ := kv[1].(context.Context)
		l = l.WithContext(ctx)
		kv = kv[2:]
	}
	if len(kv)%2 != 0 {
		return errors.New("kratos: incomplete log pair")
	}
	msg := "kratos event"
	pairs := make([]any, 0, len(kv))
	for i := 0; i < len(kv); i += 2 {
		key, ok := kv[i].(string)
		if !ok {
			return errors.New("kratos: log key must be a string")
		}
		if key == klog.DefaultMessageKey {
			if s, ok := kv[i+1].(string); ok {
				msg = s
			}
			continue
		}
		pairs = append(pairs, key, kv[i+1])
	}
	switch level {
	case klog.LevelDebug:
		l.Debugw(msg, pairs...)
	case klog.LevelInfo:
		l.Infow(msg, pairs...)
	case klog.LevelWarn:
		l.Warnw(msg, pairs...)
	case klog.LevelError, klog.LevelFatal:
		l.Errorw(nil, msg, pairs...)
	default:
		return errors.New("kratos: unsupported level")
	}
	return nil
}
