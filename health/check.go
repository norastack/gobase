// Package health provides separate liveness and readiness checks. A Server can
// be mounted on an existing HTTP mux or own a listener as an app.Lifecycle.
package health

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Check must respect its context. Its error and any panic are private: probes
// never return application error strings to HTTP clients.
type Check func(context.Context) error

type flight struct {
	done    chan struct{}
	ctx     context.Context
	ok      bool
	expires time.Time
}

// A probe has at most one batch running, even if a check ignores cancellation.
// Waiters can leave independently of the request that started a batch.
type probe struct {
	mu           sync.Mutex
	checks       []Check
	current      *flight
	timeout, ttl time.Duration
}

func (p *probe) run(owner, request context.Context) bool {
	if request.Err() != nil || owner.Err() != nil {
		return false
	}
	if len(p.checks) == 0 {
		return true
	}
	p.mu.Lock()
	f := p.current
	if f != nil {
		select {
		case <-f.done:
			if !time.Now().Before(f.expires) {
				f = nil
			}
		default:
		}
	}
	if f == nil {
		ctx, cancel := context.WithTimeout(owner, p.timeout)
		f = &flight{ctx: ctx, done: make(chan struct{})}
		p.current = f
		go p.execute(f, cancel)
	}
	p.mu.Unlock()
	select {
	case <-request.Done():
		return false
	case <-f.ctx.Done():
		// Successful batches release their timer after closing done.
		select {
		case <-f.done:
			return f.ok
		default:
			return false
		}
	case <-f.done:
		return f.ok
	}
}

func (p *probe) execute(f *flight, cancel context.CancelFunc) {
	defer cancel()
	var wg sync.WaitGroup
	for _, check := range p.checks {
		wg.Go(func() {
			// Cancel siblings on failure and wake waiters without waiting for a
			// slow dependency. Keep the batch until all checks return.
			defer func() {
				if recover() != nil {
					cancel()
				}
			}()
			if check(f.ctx) != nil {
				cancel()
			}
		})
	}
	wg.Wait()
	f.ok = f.ctx.Err() == nil
	f.expires = time.Now().Add(p.ttl)
	close(f.done)
}

func validateChecks(checks []Check) error {
	for _, fn := range checks {
		if fn == nil {
			return errors.New("health: nil check")
		}
	}
	return nil
}
