package authz

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/norastack/gobase/internal/ctxcheck"
)

// RefreshConfig requires a cancellable, authoritative full-snapshot loader.
// A repeated version must return the exact same ordered data. MaxAge bounds
// the time since the start of the last successful load.
type RefreshConfig struct {
	Load                      func(context.Context) (Policy, error)
	Interval, Timeout, MaxAge time.Duration
	AllowStaleOnError         bool
}

// Status contains no policy data or underlying loader diagnostics.
type Status struct {
	Ready       bool
	Version     uint64
	LastSuccess time.Time
	Failures    uint64
	LastError   error
}

// Refresher is a single-use lifecycle and evaluator. It borrows the loader.
type Refresher struct {
	cfg      RefreshConfig
	mu       sync.Mutex
	cancel   context.CancelFunc
	done     chan struct{}
	active   context.Context
	status   Status
	loadedAt time.Time
	current  *snapshot
}

// NewRefresher validates the schedule without loading any data.
func NewRefresher(cfg RefreshConfig) (*Refresher, error) {
	if cfg.Load == nil || cfg.Interval <= 0 || cfg.Timeout <= 0 || cfg.MaxAge <= cfg.Interval || cfg.Timeout >= cfg.MaxAge {
		return nil, errors.New("authz: invalid refresh settings")
	}
	return &Refresher{cfg: cfg}, nil
}

// Start loads once synchronously and refreshes until ctx is canceled or Stop
// is called. An initial failure does not leave a background task running.
func (r *Refresher) Start(ctx context.Context) error {
	r.mu.Lock()
	if r.done != nil || r.cfg.Load == nil {
		r.mu.Unlock()
		return errors.New("authz: invalid start")
	}
	run, cancel := context.WithCancel(ctx)
	r.active, r.cancel, r.done = run, cancel, make(chan struct{})
	r.mu.Unlock()
	if err := r.refresh(run); err != nil {
		cancel()
		close(r.done)
		return err
	}
	go func() {
		defer close(r.done)
		defer cancel()
		ticker := time.NewTicker(r.cfg.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-run.Done():
				return
			case <-ticker.C:
				_ = r.refresh(run) // Status records refresh failures.
			}
		}
	}()
	return nil
}

func (r *Refresher) refresh(ctx context.Context) error {
	if err := ctxcheck.Err(ctx); err != nil {
		return err
	}
	started := time.Now()
	load, cancel := context.WithTimeout(ctx, r.cfg.Timeout)
	defer cancel()
	var p Policy
	err := ctxcheck.Err(load)
	if err == nil {
		p, err = r.cfg.Load(load)
	}
	var candidate *snapshot
	if err != nil {
		err = ErrUnavailable
	} else if err = ctxcheck.Err(load); err == nil {
		candidate, err = compile(p)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctxcheck.Err(ctx); err != nil {
		return err
	}
	if err == nil && r.current != nil {
		old := r.current.policy
		if p.Version < old.Version || p.Version == old.Version && (!slices.Equal(p.Bindings, old.Bindings) || !slices.Equal(p.Rules, old.Rules)) {
			err = ErrVersion
		}
	}
	if cause := ctxcheck.Err(load); cause != nil {
		err = cause
	}
	r.status.LastError = err
	if err != nil {
		r.status.Failures++
		return err
	}
	r.current, r.loadedAt = candidate, started
	r.status.LastSuccess = time.Now()
	r.status.Version = p.Version
	return nil
}

// Stop cancels refresh and waits up to ctx's deadline. After a timeout the
// caller can wait again before releasing the loader's resources.
func (r *Refresher) Stop(ctx context.Context) error {
	r.mu.Lock()
	cancel, done := r.cancel, r.done
	r.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Refresher) state() (*snapshot, Status) {
	r.mu.Lock()
	defer r.mu.Unlock()
	status := r.status
	status.Ready = r.current != nil && ctxcheck.Err(r.active) == nil && (r.cfg.AllowStaleOnError || status.LastError == nil) && time.Since(r.loadedAt) < r.cfg.MaxAge
	if !status.Ready {
		return nil, status
	}
	return r.current, status
}

// Status reports freshness and the most recent sanitized failure.
func (r *Refresher) Status() Status { _, s := r.state(); return s }

// Decide rejects requests outside the configured freshness window.
func (r *Refresher) Decide(ctx context.Context, q Request) (Decision, error) {
	return r.DecideAtLeast(ctx, q, 0)
}

// DecideAtLeast also enforces a trusted minimum policy version.
func (r *Refresher) DecideAtLeast(ctx context.Context, q Request, minVersion uint64) (Decision, error) {
	s, _ := r.state()
	return decide(ctx, s, q, minVersion)
}
