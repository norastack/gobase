// Package kratos runs blocking Kratos transports under app.Lifecycle,
// borrowing an optional Registrar. The host application owns OS signals.
// Do not also pass these servers or this instance to a Kratos App.
package kratos

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-kratos/kratos/v2/registry"
	"github.com/go-kratos/kratos/v2/transport"
	"github.com/norastack/gobase/internal/ctxcheck"
)

var (
	ErrConfig  = errors.New("kratos: invalid lifecycle configuration")
	ErrStarted = errors.New("kratos: adapter already started or stopped")
	ErrExited  = errors.New("kratos: server exited unexpectedly")
)

// Config uses explicit advertised endpoints. Ready must wait for all listeners
// and honor its context. Drain, if supplied, must be nonblocking. Timeout
// bounds startup and the independent rollback after a failed Start.
type Config struct {
	Servers   []transport.Server
	Ready     func(context.Context) error
	Drain     func()
	Timeout   time.Duration
	Registrar registry.Registrar
	Instance  registry.ServiceInstance
}

// Adapter is a single-use transport and registration lifecycle.
type Adapter struct {
	cfg                           Config
	mu                            sync.Mutex
	started, stopping, registered bool
	pending                       <-chan error
	cancelStart, cancelRun        context.CancelFunc
	drain                         sync.Once
	ready, done, stopped          chan struct{}
	exitOnce                      sync.Once
	launched                      bool
	runners                       sync.WaitGroup
	runErr, stopErr               error
}

func absent(v any) bool {
	r := reflect.ValueOf(v)
	switch r.Kind() {
	case reflect.Invalid:
		return true
	case reflect.Func, reflect.Map, reflect.Pointer, reflect.Slice, reflect.Chan:
		return r.IsNil()
	}
	return false
}

// New validates and snapshots registration data without opening listeners.
func New(c Config) (*Adapter, error) {
	if len(c.Servers) == 0 || c.Timeout <= 0 || c.Ready == nil {
		return nil, ErrConfig
	}
	for _, s := range c.Servers {
		if absent(s) {
			return nil, ErrConfig
		}
	}
	if c.Registrar != nil {
		if absent(c.Registrar) || strings.TrimSpace(c.Instance.ID) == "" || strings.TrimSpace(c.Instance.Name) == "" || len(c.Instance.Endpoints) == 0 {
			return nil, ErrConfig
		}
		for _, endpoint := range c.Instance.Endpoints {
			u, err := url.Parse(endpoint)
			if err != nil || u.Scheme == "" || u.Hostname() == "" || u.User != nil {
				return nil, ErrConfig
			}
		}
	}
	c.Servers = slices.Clone(c.Servers)
	c.Instance = clone(c.Instance)
	return &Adapter{cfg: c, ready: make(chan struct{}), done: make(chan struct{}), stopped: make(chan struct{})}, nil
}

func clone(v registry.ServiceInstance) registry.ServiceInstance {
	v.Endpoints = slices.Clone(v.Endpoints)
	v.Metadata = maps.Clone(v.Metadata)
	return v
}

// Start launches the blocking transports, waits for Ready, then registers.
// Only a successful registration is deregistered. On ambiguous failure,
// rollback is the registrar’s responsibility, with its own ownership proof.
func (a *Adapter) Start(ctx context.Context) error {
	a.mu.Lock()
	if a.started {
		a.mu.Unlock()
		return ErrStarted
	}
	a.started = true
	if err := ctxcheck.Err(ctx); err != nil {
		a.stopping = true
		close(a.ready)
		close(a.done)
		close(a.stopped)
		a.mu.Unlock()
		return err
	}
	budget, releaseBudget := context.WithTimeout(ctx, a.cfg.Timeout)
	defer releaseBudget()
	start, cancel := context.WithCancelCause(budget)
	defer cancel(nil)
	run, stop := context.WithCancel(context.WithoutCancel(ctx))
	a.cancelStart, a.cancelRun = func() { cancel(nil) }, stop
	a.mu.Unlock()
	err := ctxcheck.Err(start)
	if err == nil {
		a.launched = true
		for _, s := range a.cfg.Servers {
			a.runners.Go(func() {
				err := s.Start(run)
				a.mu.Lock()
				defer a.mu.Unlock()
				if !a.stopping {
					a.runErr = errors.Join(a.runErr, ErrExited, err)
					a.exitOnce.Do(func() { close(a.done) })
					cancel(ErrExited)
				} else if err != nil && !errors.Is(err, context.Canceled) {
					a.runErr = errors.Join(a.runErr, err)
				}
			})
		}
		err = a.cfg.Ready(start)
	}
	if err == nil && ctxcheck.Err(start) == nil && a.cfg.Registrar != nil {
		instance := clone(a.cfg.Instance)
		// Never hold transport shutdown hostage to an uncooperative
		// registrar. Exactly one of Start and shutdown consumes the result.
		result := make(chan error, 1)
		go func() {
			if err := ctxcheck.Err(start); err != nil {
				result <- err
				return
			}
			result <- a.cfg.Registrar.Register(start, &instance)
		}()
		select {
		case err = <-result:
			a.registered = err == nil
		case <-start.Done():
			a.pending = result
		}
	}
	a.mu.Lock()
	if err == nil {
		err = ctxcheck.Err(start)
	}
	// A failed listener can interrupt Ready or Register. Preserve the
	// failure without reporting our own interruption as an OS signal.
	interrupted := a.runErr != nil && context.Cause(start) == ErrExited && errors.Is(err, context.Canceled)
	if interrupted {
		err = a.runErr
	}
	close(a.ready)
	a.mu.Unlock()
	if err == nil {
		return nil
	}
	rollback, release := context.WithTimeout(context.WithoutCancel(ctx), a.cfg.Timeout)
	defer release()
	stopErr := a.Stop(rollback)
	// A completed Stop already includes runErr. A timed-out Stop may
	// only contain its deadline, so retain the startup cause in that case.
	if interrupted && errors.Is(stopErr, err) {
		return stopErr
	}
	return errors.Join(err, stopErr)
}

// Done reports an unexpected transport exit or the end of normal shutdown.
// Check Err for runtime failures. Stop is required in either case.
func (a *Adapter) Done() <-chan struct{} { return a.done }

// Err reports transport failures, excluding registrar and shutdown errors.
func (a *Adapter) Err() error { a.mu.Lock(); defer a.mu.Unlock(); return a.runErr }

// Drain invokes the host's readiness withdrawal callback at most once.
func (a *Adapter) Drain() {
	a.drain.Do(func() {
		if a.cfg.Drain != nil {
			a.cfg.Drain()
		}
	})
}

// Stop withdraws readiness, deregisters once and stops all servers even
// when deregistration fails. A timed-out caller can observe Stopped later.
func (a *Adapter) Stop(ctx context.Context) error {
	a.mu.Lock()
	if !a.stopping {
		a.stopping = true
		if !a.started {
			a.started = true
			close(a.ready)
			close(a.done)
			close(a.stopped)
		} else {
			a.cancelStart()
			go a.shutdown(ctx)
		}
	}
	a.mu.Unlock()
	select {
	case <-a.stopped:
		return a.stopErr
	default:
	}
	select {
	case <-a.stopped:
		return a.stopErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Stopped closes after deregistration, Stop callbacks and Start calls finish.
func (a *Adapter) Stopped() <-chan struct{} { return a.stopped }

func (a *Adapter) shutdown(ctx context.Context) {
	release := context.AfterFunc(ctx, a.cancelRun)
	defer release()
	<-a.ready
	if !a.launched {
		a.cancelRun()
		a.exitOnce.Do(func() { close(a.done) })
		close(a.stopped)
		return
	}
	a.Drain()
	var deregister error
	var stops sync.WaitGroup
	if a.pending != nil {
		a.cancelRun()
		stops.Go(func() {
			if err := <-a.pending; err == nil {
				// A late success is ours to undo even after Stop expired.
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.cfg.Timeout)
				defer cancel()
				instance := clone(a.cfg.Instance)
				deregister = a.cfg.Registrar.Deregister(cleanup, &instance)
			}
		})
	} else if a.registered {
		instance := clone(a.cfg.Instance)
		returned := make(chan struct{})
		stops.Go(func() {
			defer close(returned)
			deregister = a.cfg.Registrar.Deregister(ctx, &instance)
		})
		select {
		case <-returned:
		case <-ctx.Done():
		}
	}
	errs := make([]error, len(a.cfg.Servers))
	for i, s := range a.cfg.Servers {
		stops.Go(func() { errs[i] = s.Stop(ctx) })
	}
	stops.Wait()
	a.cancelRun()
	a.runners.Wait()
	a.stopErr = errors.Join(deregister, errors.Join(errs...), a.Err(), ctx.Err())
	a.exitOnce.Do(func() { close(a.done) })
	close(a.stopped)
}
