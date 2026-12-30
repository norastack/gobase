package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"
)

// Lifecycle owns one resource. A failed Start must release any partial
// acquisition. Stop must honor the supplied shutdown deadline.
type Lifecycle interface {
	Start(context.Context) error
	Stop(context.Context) error
}

// Drainer is an optional lifecycle phase. All started components drain before
// the first Stop, including on failed startup. Drain must be non-blocking.
type Drainer interface{ Drain() }

// Hook adapts independent setup and teardown callbacks to Lifecycle.
type Hook struct {
	OnStart func(context.Context) error
	OnStop  func(context.Context) error
}

func (h Hook) Start(ctx context.Context) error {
	if h.OnStart != nil {
		return h.OnStart(ctx)
	}
	return nil
}
func (h Hook) Stop(ctx context.Context) error {
	if h.OnStop != nil {
		return h.OnStop(ctx)
	}
	return nil
}

func (c Config) execute(cmd *cobra.Command, args []string) (err error) {
	ctx := cmd.Context()
	started := 0
	defer func() {
		if started == 0 {
			return
		}
		for i := started - 1; i >= 0; i-- {
			if d, ok := c.Lifecycle[i].(Drainer); ok {
				d.Drain()
			}
		}
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.ShutdownTimeout)
		defer cancel()
		for i := started - 1; i >= 0; i-- {
			if stopErr := c.Lifecycle[i].Stop(shutdown); stopErr != nil {
				err = errors.Join(err, fmt.Errorf("app: stop component %d: %w", i, stopErr))
			}
		}
		if shutdown.Err() != nil && !errors.Is(err, shutdown.Err()) {
			err = errors.Join(err, shutdown.Err())
		}
	}()
	for i, component := range c.Lifecycle {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := component.Start(ctx); err != nil {
			return fmt.Errorf("app: start component %d: %w", i, err)
		}
		started++
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.BeforeRun != nil {
		if err := c.BeforeRun(cmd, args); err != nil {
			return fmt.Errorf("app: before run: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.RunE(cmd, args)
}

// UsageError marks flag, positional argument, configuration and validation errors.
type UsageError struct{ Err error }

func (e *UsageError) Error() string { return e.Err.Error() }
func (e *UsageError) Unwrap() error { return e.Err }

// ExitCode maps nil, usage errors, cancellation, deadline and other failures
// to process exit codes. Cleanup failures also count as runtime failures.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var usage *UsageError
	switch {
	case errors.As(err, &usage):
		return 2
	case errors.Is(err, context.DeadlineExceeded):
		return 124
	case errors.Is(err, context.Canceled):
		return 130
	default:
		return 1
	}
}

// RunContext reports errors to cmd's stderr and returns without calling os.Exit.
func RunContext(ctx context.Context, cmd *cobra.Command) int {
	err := cmd.ExecuteContext(ctx)
	if err != nil && cmd.SilenceErrors {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), err) // Preserve the command exit code even if stderr fails.
	}
	return ExitCode(err)
}

const defaultShutdownTimeout = 15 * time.Second
