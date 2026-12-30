package ctxcheck

import (
	"context"
	"testing"
	"time"
)

type delayedTimer struct{ context.Context }

func (delayedTimer) Deadline() (time.Time, bool) { return time.Now(), true }

func TestErr(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := Err(ctx); err != nil {
		t.Fatal(err)
	}
	if err := Err(delayedTimer{ctx}); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
	cancel()
	if err := Err(delayedTimer{ctx}); err != context.Canceled {
		t.Fatal(err)
	}
}
