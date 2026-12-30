// Package httpserver owns the single-use lifecycle of a net/http server.
// Start binds synchronously; callers observe Serve via Done and Err, then
// call Stop with an independent shutdown budget, including after Serve fails.
package httpserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
)

var (
	ErrConfig  = errors.New("httpserver: invalid configuration")
	ErrStarted = errors.New("httpserver: endpoint already started or stopped")
	ErrTLS     = errors.New("httpserver: invalid TLS configuration")
)

// Endpoint implements app.Lifecycle without depending on app. Do not copy it.
type Endpoint struct {
	server               *http.Server
	network              string
	mu                   sync.Mutex
	started, stopping    bool
	cancelStart          context.CancelFunc
	addr                 string
	serveErr, stopErr    error
	bound, done, stopped chan struct{}
}

// New takes exclusive ownership of a fresh, unused server on success.
// A nil TLSConfig explicitly selects plaintext. The caller must not mutate
// or serve the server or its TLS configuration after New returns.
func New(server *http.Server, network string) (*Endpoint, error) {
	if server == nil || nilValue(server.Handler) || server.ReadHeaderTimeout <= 0 ||
		server.IdleTimeout < 0 || server.ReadTimeout < 0 || server.WriteTimeout < 0 ||
		server.MaxHeaderBytes < 0 || network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, ErrConfig
	}
	host, port, err := net.SplitHostPort(server.Addr)
	if err != nil || strings.TrimSpace(host) != host || strings.ContainsAny(host, " \n\t\r") {
		return nil, ErrConfig
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return nil, ErrConfig
	}
	if server.TLSConfig != nil {
		if err := validateTLS(server.TLSConfig); err != nil {
			return nil, err
		}
	}
	return &Endpoint{
		server: server, network: network, bound: make(chan struct{}),
		done: make(chan struct{}), stopped: make(chan struct{}),
	}, nil
}

func nilValue(v any) bool {
	switch r := reflect.ValueOf(v); r.Kind() {
	case reflect.Invalid:
		return true
	case reflect.Func, reflect.Chan, reflect.Map, reflect.Slice, reflect.Pointer:
		return r.IsNil()
	}
	return false
}

// Start binds once. ctx limits startup only, not existing request lifetimes.
// Start failure is terminal, releases the listener and closes Done.
func (e *Endpoint) Start(ctx context.Context) error {
	e.mu.Lock()
	if e.started {
		e.mu.Unlock()
		return ErrStarted
	}
	e.started = true
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	e.cancelStart = cancel
	e.mu.Unlock()

	var l net.Listener
	err := ctx.Err()
	if err == nil && e.server.TLSConfig != nil {
		err = validateTLS(e.server.TLSConfig)
	}
	if err == nil {
		l, err = (&net.ListenConfig{}).Listen(ctx, e.network, e.server.Addr)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cancelStart = nil
	defer close(e.bound)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		if l != nil {
			err = errors.Join(err, l.Close())
		}
		e.serveErr = err
		close(e.done)
		return err
	}
	e.addr = l.Addr().String()
	go e.serve(l)
	return nil
}

func (e *Endpoint) serve(l net.Listener) {
	var err error
	if e.server.TLSConfig == nil {
		err = e.server.Serve(l)
	} else {
		err = e.server.ServeTLS(l, "", "")
	}
	// ServeTLS may fail before handing the listener to Serve.
	_ = l.Close()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopping && err == http.ErrServerClosed {
		err = nil
	}
	e.serveErr = err
	close(e.done)
}

// Addr returns the bound address, including an assigned ephemeral port.
// It is empty before binding and stays available for diagnostics after Stop.
func (e *Endpoint) Addr() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.addr
}

// Done closes when Start fails, Serve exits or Stop precedes Start.
// Waiting for Done alone does not guarantee that requests have drained.
func (e *Endpoint) Done() <-chan struct{} { return e.done }

// Err reports Start or Serve failure. Stop separately reports shutdown errors.
func (e *Endpoint) Err() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.serveErr
}

// Stopped closes when the server's shutdown and Serve calls both finish.
// Hijacked connections and handlers ignoring cancellation may still be live.
func (e *Endpoint) Stopped() <-chan struct{} { return e.stopped }

// Stop initiates one shared shutdown. The first context governs graceful
// drain. Every caller, including the first, can leave when its budget expires.
// A blocked server hook may delay completion beyond that budget.
func (e *Endpoint) Stop(ctx context.Context) error {
	e.mu.Lock()
	if !e.stopping {
		e.stopping = true
		if !e.started {
			e.started = true
			close(e.bound)
			close(e.done)
			close(e.stopped)
		} else {
			if e.cancelStart != nil {
				e.cancelStart()
			}
			go e.shutdown(ctx)
		}
	}
	e.mu.Unlock()
	select {
	case <-e.stopped:
		return e.stopErr
	default:
	}
	select {
	case <-e.stopped:
		return e.stopErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *Endpoint) shutdown(ctx context.Context) {
	<-e.bound
	var shutdown, forced error
	if e.Addr() != "" {
		shutdown = e.server.Shutdown(ctx)
		if shutdown != nil {
			forced = e.server.Close()
		}
	}
	<-e.done
	e.stopErr = errors.Join(e.Err(), shutdown, forced)
	// Shutdown can return nil after waiting on an uncooperative BaseContext.
	if err := ctx.Err(); err != nil && !errors.Is(e.stopErr, err) {
		e.stopErr = errors.Join(e.stopErr, err)
	}
	close(e.stopped)
}
