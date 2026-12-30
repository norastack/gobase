// Package logr connects controller-runtime and other logr clients to gobase/log.
package logr

import (
	"github.com/go-logr/logr"
	"github.com/norastack/gobase/log"
)

// New maps V(0) to info and V(1)..V(4) to debug. Higher verbosity stays disabled.
// Pass an already request-bound logger when the caller has a context.
func New(l *log.Logger) logr.Logger {
	return logr.FromSlogHandler(l.Slog().Handler())
}
