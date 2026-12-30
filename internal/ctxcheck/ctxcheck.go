// Package ctxcheck checks deadlines even before the context timer fires.
package ctxcheck

import (
	"context"
	"time"
)

// Err preserves observed cancellation and checks an unexpired context's wall
// clock deadline. A nil result cannot guarantee time for subsequent work.
func Err(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}
