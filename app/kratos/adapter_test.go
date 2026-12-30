package kratos_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v2/registry"
	"github.com/go-kratos/kratos/v2/transport"
	"github.com/norastack/gobase/app"
	"github.com/norastack/gobase/app/kratos"
)

var _ app.Lifecycle = (*kratos.Adapter)(nil)
var _ app.Drainer = (*kratos.Adapter)(nil)

type server struct {
	started, stop chan struct{}
	starts, stops atomic.Int32
	exit          chan error
}

func newServer() *server {
	return &server{started: make(chan struct{}), stop: make(chan struct{}), exit: make(chan error, 1)}
}
func (s *server) Start(ctx context.Context) error {
	s.starts.Add(1)
	close(s.started)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.stop:
		return nil
	case err := <-s.exit:
		return err
	}
}
func (s *server) ready(ctx context.Context) error {
	select {
	case <-s.started:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (s *server) Stop(context.Context) error {
	s.stops.Add(1)
	close(s.stop)
	return nil
}

type registrar struct {
	reg, dereg      atomic.Int32
	reject, cleanup error
	block           chan struct{}
}

func (r *registrar) Register(_ context.Context, i *registry.ServiceInstance) error {
	r.reg.Add(1)
	if i.Metadata["env"] != "test" {
		return errors.New("external metadata shared")
	}
	i.Metadata["env"] = "changed"
	return r.reject
}
func (r *registrar) Deregister(_ context.Context, i *registry.ServiceInstance) error {
	r.dereg.Add(1)
	if i.Metadata["env"] != "test" {
		return errors.New("shared snapshot")
	}
	if r.block != nil {
		<-r.block
	}
	return r.cleanup
}
func config(s *server, r *registrar) kratos.Config {
	return kratos.Config{Timeout: time.Second, Servers: []transport.Server{s}, Ready: s.ready, Registrar: r, Instance: registry.ServiceInstance{
		ID: "unique", Name: "test", Endpoints: []string{"grpc://127.0.0.1:12345"}, Metadata: map[string]string{"env": "test"},
	}}
}
func TestStartup(t *testing.T) {
	for _, tc := range []string{"cancel", "reject", "ready", "exit"} {
		s, r := newServer(), new(registrar)
		root := errors.New("failure")
		cfg := config(s, r)
		ctx, cancel := context.WithCancel(t.Context())
		switch tc {
		case "cancel":
			cancel()
			root = context.Canceled
		case "reject":
			r.reject = root
		case "ready":
			cfg.Ready = func(context.Context) error { return root }
		case "exit":
			s.exit <- root
			cfg.Ready = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
		}
		a, err := kratos.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		err = a.Start(ctx)
		cancel()
		if !errors.Is(err, root) {
			t.Fatal(tc, err)
		}
		if r.dereg.Load() != 0 {
			t.Fatal("removed other owner")
		}
		if tc == "cancel" && (s.starts.Load() != 0 || s.stops.Load() != 0) {
			t.Fatal("untouched transport stopped")
		}
		if tc != "cancel" && s.stops.Load() != 1 {
			t.Fatal(tc, "rollback")
		}
	}
}
func TestStop(t *testing.T) {
	s, r := newServer(), new(registrar)
	r.cleanup = errors.New("deregister")
	cfg := config(s, r)
	var drains atomic.Int32
	cfg.Drain = func() { drains.Add(1) }
	a, err := kratos.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Instance.Metadata["env"] = "changed"
	if err = a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(a.Start(t.Context()), kratos.ErrStarted) {
		t.Fatal("restart")
	}
	s.exit <- errors.New("unexpected")
	select {
	case <-a.Done():
	case <-time.After(time.Second):
		t.Fatal("no notification")
	}
	if !errors.Is(a.Err(), kratos.ErrExited) {
		t.Fatal(a.Err())
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			a.Drain()
			if err := a.Stop(t.Context()); !errors.Is(err, kratos.ErrExited) || !errors.Is(err, r.cleanup) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if drains.Load() != 1 || s.stops.Load() != 1 || r.reg.Load() != 1 || r.dereg.Load() != 1 {
		t.Fatal("non-idempotent")
	}
}
func TestSlowRegistry(t *testing.T) {
	s, r := newServer(), &registrar{block: make(chan struct{})}
	a, err := kratos.New(config(s, r))
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if !errors.Is(a.Stop(ctx), context.DeadlineExceeded) {
		t.Fatal("lost budget")
	}
	select {
	case <-s.stop:
	case <-time.After(time.Second):
		t.Fatal("server stop blocked by deregistration")
	}
	select {
	case <-a.Stopped():
		t.Fatal("false shutdown")
	default:
	}
	close(r.block)
	select {
	case <-a.Stopped():
	case <-time.After(time.Second):
		t.Fatal("not stopped")
	}
}
func TestInvalid(t *testing.T) {
	cfg := config(newServer(), new(registrar))
	cfg.Instance.Endpoints = []string{"bad"}
	if _, err := kratos.New(cfg); !errors.Is(err, kratos.ErrConfig) {
		t.Fatal(err)
	}
	cfg.Registrar = nil
	cfg.Servers = []transport.Server{(*server)(nil)}
	if _, err := kratos.New(cfg); !errors.Is(err, kratos.ErrConfig) {
		t.Fatal(err)
	}
}
func ExampleAdapter() {
	s := newServer()
	a, err := kratos.New(kratos.Config{Servers: []transport.Server{s}, Ready: s.ready, Timeout: time.Second})
	if err != nil {
		panic(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err = a.Start(ctx); err != nil {
		panic(err)
	}
	fmt.Println(a.Stop(ctx))
	// Output: <nil>
}
