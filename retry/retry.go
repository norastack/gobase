// Package retry runs bounded retries and cancellation-aware readiness checks.
// Callers choose which operations are safe to repeat and own the total deadline.
package retry

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"time"

	"github.com/norastack/gobase/internal/ctxcheck"
)

// ErrConfig indicates that the retry or polling configuration is invalid.
var ErrConfig = errors.New("retry: invalid configuration")

// Policy counts the first call as attempt one. Next is called after unsuccessful
// non-final attempts. Returning false stops with the original error.
type Policy struct {
	MaxAttempts int
	Next        func(attempt int, err error) (delay time.Duration, retry bool)
}

// Backoff doubles Initial up to Max. Jitter is a fraction in [0,1] which
// randomly shortens the bounded delay. One selects full jitter.
type Backoff struct {
	Initial, Max time.Duration
	Jitter       float64
}

// Exponential returns a policy with capped exponential backoff. Retryable must
// explicitly classify failures, and must be safe for any concurrent callers.
func Exponential(maxAttempts int, b Backoff, retryable func(error) bool) (Policy, error) {
	if maxAttempts < 1 || b.Initial <= 0 || b.Max < b.Initial || math.IsNaN(b.Jitter) || b.Jitter < 0 || b.Jitter > 1 || retryable == nil {
		return Policy{}, ErrConfig
	}
	return Policy{MaxAttempts: maxAttempts, Next: func(attempt int, err error) (time.Duration, bool) {
		if attempt < 1 || attempt >= maxAttempts || !retryable(err) {
			return 0, false
		}
		d := b.Initial
		for i := 1; i < attempt && d < b.Max; i++ {
			if d > b.Max/2 {
				d = b.Max
				break
			}
			d *= 2
		}
		if b.Jitter > 0 {
			spread := float64(d) * b.Jitter
			// Use the integer bound directly near MaxInt64, where float64 rounds up.
			width := d
			if spread < float64(d) {
				width = time.Duration(spread)
			}
			if width > 0 {
				d -= time.Duration(rand.Int64N(int64(width)))
			}
		}
		return d, true
	}}, nil
}

// Do invokes fn synchronously until success, exhaustion, a permanent error or
// cancellation. A successful operation remains successful even if it canceled
// ctx itself. A negative delay preserves both ErrConfig and the original error.
func Do(ctx context.Context, p Policy, fn func(context.Context) error) error {
	if p.MaxAttempts < 1 || fn == nil || p.MaxAttempts > 1 && p.Next == nil {
		return ErrConfig
	}
	for attempt := 1; ; attempt++ {
		if err := ctxcheck.Err(ctx); err != nil {
			return err
		}
		err := fn(ctx)
		if err == nil {
			return nil
		}
		if err := ctxcheck.Err(ctx); err != nil {
			return err
		}
		if attempt == p.MaxAttempts {
			return err
		}
		delay, again := p.Next(attempt, err)
		if !again {
			return err
		}
		if delay < 0 {
			return errors.Join(ErrConfig, err)
		}
		if err := wait(ctx, delay); err != nil {
			return err
		}
	}
}

// Poll checks ready serially until it returns true, an error, or ctx is done.
// When immediate is false the first call follows one full interval.
func Poll(ctx context.Context, interval time.Duration, immediate bool, ready func(context.Context) (bool, error)) error {
	if interval <= 0 || ready == nil {
		return ErrConfig
	}
	for {
		if !immediate {
			if err := wait(ctx, interval); err != nil {
				return err
			}
		}
		immediate = false
		if err := ctxcheck.Err(ctx); err != nil {
			return err
		}
		ok, err := ready(ctx)
		if err != nil {
			return err
		}
		if ok {
			return ctxcheck.Err(ctx)
		}
	}
}

func wait(ctx context.Context, delay time.Duration) error {
	if err := ctxcheck.Err(ctx); err != nil || delay == 0 {
		return err
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctxcheck.Err(ctx)
	case <-timer.C:
		return ctxcheck.Err(ctx)
	}
}
