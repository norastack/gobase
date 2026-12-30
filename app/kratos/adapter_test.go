package kratos_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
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

type slowRegistration struct {
	entered, release chan struct{}
	failure          error
	removed          []string
}

func (r *slowRegistration) Register(_ context.Context, i *registry.ServiceInstance) error {
	i.ID = "foreign"
	close(r.entered)
	<-r.release
	return r.failure
}

func (r *slowRegistration) Deregister(ctx context.Context, i *registry.ServiceInstance) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.removed = append(r.removed, i.ID)
	return nil
}

type waitForCancel struct {
	*server
	canceled chan struct{}
}

func (s waitForCancel) Start(ctx context.Context) error {
	close(s.started)
	<-ctx.Done()
	close(s.canceled)
	return ctx.Err()
}

func TestRegistrationPastShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, failure := range []error{nil, errors.New("registration rejected")} {
			s := waitForCancel{newServer(), make(chan struct{})}
			r := &slowRegistration{entered: make(chan struct{}), release: make(chan struct{}), failure: failure}
			cfg := config(s.server, nil)
			cfg.Servers = []transport.Server{s}
			cfg.Timeout = 50 * time.Millisecond
			cfg.Registrar = r
			drained := make(chan struct{})
			cfg.Drain = func() { close(drained) }
			a, err := kratos.New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			started := make(chan error, 1)
			go func() { started <- a.Start(t.Context()) }()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			for _, ch := range []chan struct{}{r.entered, drained, s.stop, s.canceled} {
				select {
				case <-ch:
				case <-ctx.Done():
					t.Fatal("startup rollback blocked by Register")
				}
			}
			select {
			case err := <-started:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("Start ignored its budget")
			}
			select {
			case <-a.Stopped():
				t.Fatal("registration still running")
			default:
			}
			close(r.release)
			if err := a.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				t.Fatal(err)
			}
			if failure == nil && (len(r.removed) != 1 || r.removed[0] != "unique") || failure != nil && len(r.removed) != 0 {
				t.Fatal("wrong instance removed", r.removed)
			}
		}
	})
}

type cleanupFailure struct {
	*server
	failure error
}

func (s cleanupFailure) Stop(ctx context.Context) error {
	return errors.Join(s.server.Stop(ctx), s.failure)
}

func TestStartupExitCode(t *testing.T) {
	for _, external := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s := newServer()
		cfg := config(s, new(registrar))
		cleanup := errors.New("stop failure")
		cfg.Servers = []transport.Server{cleanupFailure{s, cleanup}}
		root := errors.New("listen failure")
		want := 1
		if external {
			root, want = context.Canceled, 130
		}
		cfg.Ready = func(start context.Context) error {
			if external {
				cancel()
			} else {
				s.exit <- root
			}
			<-start.Done()
			return fmt.Errorf("readiness: %w", start.Err())
		}
		a, err := kratos.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.Start(ctx); !errors.Is(err, root) || !errors.Is(err, cleanup) || strings.Count(err.Error(), root.Error()) != 1 || app.ExitCode(err) != want {
			t.Fatalf("startup %v, exit %d, want %d", err, app.ExitCode(err), want)
		}
	}
}

// A parent with a deadline but a delayed cancellation notification.
type delayedTimer struct {
	context.Context
	deadline time.Time
}

func (d delayedTimer) Deadline() (time.Time, bool) { return d.deadline, true }

type delayedSuccess struct{ *registrar }

func (r delayedSuccess) Register(ctx context.Context, i *registry.ServiceInstance) error {
	time.Sleep(time.Second)
	return r.registrar.Register(ctx, i)
}

func TestStartupDeadlineBeforeTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, stage := range []string{"ready", "before registration", "after registration"} {
			s, r := newServer(), new(registrar)
			cfg := config(s, r)
			cfg.Timeout = 2 * time.Second
			if stage == "after registration" {
				cfg.Registrar = delayedSuccess{r}
			} else {
				cfg.Ready = func(ctx context.Context) error {
					time.Sleep(time.Second)
					return ctx.Err()
				}
				if stage == "ready" {
					cfg.Registrar = nil
				}
			}
			a, err := kratos.New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			parent := delayedTimer{t.Context(), time.Now().Add(time.Second)}
			if err := a.Start(parent); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(stage, err)
			}
			var want int32
			if stage == "after registration" {
				want = 1
			}
			if r.reg.Load() != want || r.dereg.Load() != want || s.stops.Load() != 1 {
				t.Fatal(stage, "wrong rollback")
			}
		}
	})
}
