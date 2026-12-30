// Package store adapts the context-aware error logger used by stores.
package store

import (
	"context"
	"github.com/norastack/gobase/log"
)

// Logger implements the store error callback.
type Logger struct{ logger *log.Logger }

// New binds the callback to a particular logger.
func New(l *log.Logger) *Logger { return &Logger{logger: l.AddCallerSkip(1)} }

// Error records a classified error with request context.
func (l *Logger) Error(ctx context.Context, err error, msg string, kv ...any) {
	l.logger.WithContext(ctx).Errorw(err, msg, kv...)
}
