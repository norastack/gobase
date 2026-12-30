// Package lifecycle_test demonstrates registration and policy failure handling
// with an in-memory transport, a fake registry and a virtual clock.
package lifecycle_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-kratos/kratos/v2/registry"
	"github.com/go-kratos/kratos/v2/transport"
	"github.com/norastack/gobase/app"
	"github.com/norastack/gobase/app/kratos"
	"github.com/norastack/gobase/authz"
	"github.com/spf13/cobra"
)

type listener struct {
	started, stopped chan struct{}
	drained          atomic.Bool
}

func (l *listener) Start(ctx context.Context) error {
	close(l.started)
	<-ctx.Done()
	return ctx.Err()
}

func (l *listener) Stop(ctx context.Context) error {
	close(l.stopped)
	if !l.drained.Load() {
		return errors.New("listener stopped before drain")
	}
	return ctx.Err()
}

type registrar struct {
	delay   time.Duration
	failure error
	removed []string
}

func (r *registrar) Register(context.Context, *registry.ServiceInstance) error {
	time.Sleep(r.delay) // Inject an upstream that ignores context cancellation.
	return r.failure
}

func (r *registrar) Deregister(ctx context.Context, s *registry.ServiceInstance) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.removed = append(r.removed, s.ID)
	return nil
}

func TestServiceLifecycle(t *testing.T) {
	for _, scenario := range []string{"register rejected", "register late", "refresh failed"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { run(t, scenario) })
		})
	}
}

func run(t *testing.T, scenario string) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var loads int
	policies, err := authz.NewRefresher(authz.RefreshConfig{
		Interval: time.Second, MaxAge: 5 * time.Second, Timeout: time.Second,
		Load: func(context.Context) (authz.Policy, error) {
			loads++
			if loads > 1 {
				return authz.Policy{}, errors.New("policy source down")
			}
			return authz.Policy{Version: 1, Rules: []authz.Rule{{
				Namespace: "team", Subject: "reader", Kind: "item", Action: "list", Effect: authz.Allow,
			}}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	l := &listener{started: make(chan struct{}), stopped: make(chan struct{})}
	r := new(registrar)
	want := context.Canceled
	switch scenario {
	case "register rejected":
		r.failure = errors.New("registration rejected")
		want = r.failure
	case "register late":
		r.delay = 3 * time.Second
		want = context.DeadlineExceeded
	}
	service, err := kratos.New(kratos.Config{
		Servers: []transport.Server{l}, Timeout: time.Second,
		Ready: func(ctx context.Context) error {
			select {
			case <-l.started:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		Drain:     func() { l.drained.Store(true) },
		Registrar: r, Instance: registry.ServiceInstance{ID: "demo-start-1", Name: "demo", Endpoints: []string{"grpc://localhost:1234"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var published atomic.Bool
	ready := func() bool { return published.Load() && !l.drained.Load() && policies.Status().Ready }
	cmd, err := app.New(app.Config{
		Use: "demo", NoConfig: true, Lifecycle: []app.Lifecycle{policies, service},
		RunE: func(cmd *cobra.Command, _ []string) error {
			published.Store(true)
			q := authz.Request{Namespace: "team", Subject: "reader", Kind: "item", Action: "list"}
			d, err := policies.Decide(cmd.Context(), q)
			if !ready() || err != nil || !d.Allowed {
				t.Fatal("initial policy unavailable")
			}
			time.Sleep(1500 * time.Millisecond)
			d, err = policies.Decide(cmd.Context(), q)
			if ready() || d.Allowed || !errors.Is(err, authz.ErrUnavailable) {
				t.Fatal("stale allow survived refresh failure")
			}
			cancel()
			return cmd.Context().Err()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd.SetArgs([]string{})
	err = cmd.ExecuteContext(ctx)
	if !errors.Is(err, want) || published.Load() != (scenario == "refresh failed") {
		t.Fatal("unexpected startup or shutdown", err)
	}
	if !l.drained.Load() || ready() || policies.Status().Ready {
		t.Fatal("did not drain")
	}
	select {
	case <-l.stopped:
	default:
		t.Fatal("listener still running")
	}
	// Keep the borrowed registry available until even late callbacks finish.
	<-service.Stopped()
	if r.failure == nil && (len(r.removed) != 1 || r.removed[0] != "demo-start-1") || r.failure != nil && len(r.removed) != 0 {
		t.Fatal("wrong registration cleanup", r.removed)
	}
}
