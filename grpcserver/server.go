// Package grpcserver validates gRPC registrations, owns a listener and
// publishes per-instance health status. It implements app.Lifecycle and
// app.Drainer without depending on app.
package grpcserver

import (
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

var (
	ErrConfig  = errors.New("grpcserver: invalid configuration")
	ErrStarted = errors.New("grpcserver: already started, drained or stopped")
)

// Config selects the address and the required service names. Supply
// credentials, limits and interceptors as standard grpc.ServerOptions.
type Config struct {
	Network, Addr string
	Required      []string
	Options       []grpc.ServerOption
}

// Endpoint owns one server. Create a fresh endpoint for every restart.
type Endpoint struct {
	network, address           string
	options                    []grpc.ServerOption
	services                   []service
	health                     *health.Server
	mu                         sync.Mutex
	server                     *grpc.Server
	started, drained, stopping bool
	cancel                     context.CancelFunc
	addr                       string
	runErr, stopErr            error
	bound, done, stopped       chan struct{}
}

// New validates registrations without opening sockets or registering any
// service on a live server. A nil register permits a health-only endpoint.
func New(cfg Config, register Register) (*Endpoint, error) {
	if cfg.Network != "tcp" && cfg.Network != "tcp4" && cfg.Network != "tcp6" {
		return nil, ErrConfig
	}
	host, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil || strings.ContainsAny(host, " \r\n\t") {
		return nil, ErrConfig
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return nil, ErrConfig
	}
	for _, opt := range cfg.Options {
		if opt == nil {
			return nil, ErrConfig
		}
	}
	services, err := collect(register, cfg.Required)
	if err != nil {
		return nil, err
	}
	e := &Endpoint{
		network: cfg.Network, address: cfg.Addr, options: slices.Clone(cfg.Options),
		services: services, health: health.NewServer(),
		bound: make(chan struct{}), done: make(chan struct{}), stopped: make(chan struct{}),
	}
	e.publish(healthpb.HealthCheckResponse_NOT_SERVING)
	return e, nil
}

func (e *Endpoint) publish(status healthpb.HealthCheckResponse_ServingStatus) {
	e.health.SetServingStatus("", status)
	for _, svc := range e.services {
		e.health.SetServingStatus(svc.desc.ServiceName, status)
	}
}

// Start binds the listener before returning. ctx controls startup only.
func (e *Endpoint) Start(ctx context.Context) error {
	e.mu.Lock()
	if e.started || e.drained {
		e.mu.Unlock()
		return ErrStarted
	}
	e.started = true
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	e.cancel = cancel
	e.mu.Unlock()
	server := grpc.NewServer(e.options...)
	for _, svc := range e.services {
		server.RegisterService(&svc.desc, svc.impl)
	}
	healthpb.RegisterHealthServer(server, e.health)
	var listener net.Listener
	err := ctx.Err()
	if err == nil {
		listener, err = (&net.ListenConfig{}).Listen(ctx, e.network, e.address)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	defer close(e.bound)
	e.cancel = nil
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		server.Stop()
		if listener != nil {
			err = errors.Join(err, listener.Close())
		}
		e.runErr = err
		e.drainLocked()
		close(e.done)
		return err
	}
	e.addr = listener.Addr().String()
	e.server = server
	go func() {
		err := server.Serve(listener)
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.stopping && err == grpc.ErrServerStopped {
			err = nil
		}
		e.runErr = err
		e.drainLocked()
		close(e.done)
	}()
	return nil
}

// SetReady updates overall and per-service health together. Changes before
// listening or after Drain are ignored.
func (e *Endpoint) SetReady(ready bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.server == nil || e.drained {
		return
	}
	s := healthpb.HealthCheckResponse_NOT_SERVING
	if ready {
		s = healthpb.HealthCheckResponse_SERVING
	}
	e.publish(s)
}

func (e *Endpoint) drainLocked() {
	if !e.drained {
		e.drained = true
		e.health.Shutdown()
	}
}

// Drain irreversibly marks all names NOT_SERVING. Direct callers still
// need application admission checks until Stop closes the transport.
func (e *Endpoint) Drain() { e.mu.Lock(); defer e.mu.Unlock(); e.drainLocked() }

// Addr returns the actual address or an empty string before a successful bind.
func (e *Endpoint) Addr() string { e.mu.Lock(); defer e.mu.Unlock(); return e.addr }

// Err reports listener or Serve failures.
func (e *Endpoint) Err() error { e.mu.Lock(); defer e.mu.Unlock(); return e.runErr }

// Done closes when Serve exits, Start fails or an unstarted endpoint stops.
func (e *Endpoint) Done() <-chan struct{} { return e.done }

// Stopped closes only after all transport stop operations have returned.
func (e *Endpoint) Stopped() <-chan struct{} { return e.stopped }

// Stop shares one graceful shutdown. The first deadline triggers forced
// cancellation. A non-cooperative handler may outlive that deadline. Wait
// for Stopped separately if resources must not be released until it exits.
func (e *Endpoint) Stop(ctx context.Context) error {
	e.mu.Lock()
	if !e.stopping {
		e.stopping = true
		e.drainLocked()
		if !e.started {
			e.started = true
			close(e.bound)
			close(e.done)
			close(e.stopped)
		} else {
			if e.cancel != nil {
				e.cancel()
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
	var timeout error
	if e.server != nil {
		finished := make(chan struct{})
		go func() { e.server.GracefulStop(); close(finished) }()
		select {
		case <-finished:
		case <-ctx.Done():
			timeout = ctx.Err()
			e.server.Stop()
			<-finished
		}
	}
	<-e.done
	e.stopErr = errors.Join(e.Err(), timeout)
	close(e.stopped)
}
