package authz_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/norastack/gobase/authz"
)

func ExampleNew() {
	engine, err := authz.New(authz.Policy{
		Version:  1,
		Bindings: []authz.Binding{{Namespace: "team", Subject: "alex", Role: "reader"}},
		Rules:    []authz.Rule{{Namespace: "team", Role: "reader", Kind: "article", Name: "*", Action: "read", Effect: authz.Allow}},
	})
	if err != nil {
		panic(err)
	}
	d, err := engine.Decide(context.Background(), authz.Request{Subject: "alex", Namespace: "team", Kind: "article", Name: "guide", Action: "read"})
	fmt.Println(err == nil && d.Allowed, d.PolicyVersion)
	// Output: true 1
}

func policy(v uint64) authz.Policy {
	return authz.Policy{Version: v,
		Bindings: []authz.Binding{{Namespace: "a", Subject: "sam", Role: "editor"}},
		Rules: []authz.Rule{
			{Namespace: "a", Role: "editor", Kind: "document", Name: "*", Action: "*", Effect: authz.Allow},
			{Namespace: "b", Role: "editor", Kind: "document", Name: "*", Action: "*", Effect: authz.Allow},
			{Namespace: "a", Subject: "sam", Kind: "*", Name: "private", Action: "*", Effect: authz.Deny},
			{Namespace: "a", Role: "editor", Kind: "document", Name: "locked", Action: "edit", Effect: authz.Deny},
			{Namespace: "a", Subject: "guest", Kind: "document", Action: "list", Effect: authz.Allow},
		}}
}

var request = authz.Request{Subject: "sam", Namespace: "a", Kind: "document", Name: "guide", Action: "edit"}

func TestAccess(t *testing.T) {
	p := policy(1)
	e, err := authz.New(p)
	if err != nil {
		t.Fatal(err)
	}
	p.Rules[0].Effect = authz.Deny
	p.Bindings[0].Namespace = "b"
	for _, tc := range []struct{ subject, namespace, name, action, reason string }{
		{"sam", "a", "guide", "edit", authz.ReasonAllow},
		{"sam", "a", "private", "read", authz.ReasonDeny},
		{"sam", "a", "locked", "edit", authz.ReasonDeny},
		{"sam", "b", "guide", "edit", authz.ReasonNoMatch},
		{"editor", "a", "guide", "edit", authz.ReasonNoMatch},
		{"guest", "a", "", "list", authz.ReasonAllow},
		{"guest", "a", "guide", "list", authz.ReasonNoMatch},
	} {
		q := authz.Request{Subject: tc.subject, Namespace: tc.namespace, Kind: "document", Name: tc.name, Action: tc.action}
		d, err := e.Decide(t.Context(), q)
		if err != nil || d.Reason != tc.reason || d.Allowed != (tc.reason == authz.ReasonAllow) {
			t.Fatal(q, d, err)
		}
	}
	if d, err := e.DecideAtLeast(t.Context(), request, 2); err != authz.ErrVersion || d.Allowed {
		t.Fatal(d, err)
	}
	bad := request
	bad.Name = "*"
	if d, err := e.Decide(t.Context(), bad); err != authz.ErrRequest || d.Allowed {
		t.Fatal(d, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if d, err := e.Decide(ctx, request); err != context.Canceled || d.Allowed {
		t.Fatal(d, err)
	}
}

func TestVersionsAndConcurrentReads(t *testing.T) {
	e, err := authz.New(policy(1))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Update(policy(1)); err != authz.ErrVersion {
		t.Fatal(err)
	}
	bad := policy(2)
	bad.Bindings[0].Namespace = "*"
	if err := e.Update(bad); err != authz.ErrPolicy {
		t.Fatal(err)
	}
	bad = policy(2)
	bad.Rules[0].Subject = "other"
	if err := e.Update(bad); err != authz.ErrPolicy {
		t.Fatal(err)
	}
	if d, err := e.Decide(t.Context(), request); err != nil || !d.Allowed {
		t.Fatal(d, err)
	}
	var wg sync.WaitGroup
	for v := uint64(2); v <= 64; v++ {
		wg.Go(func() {
			if err := e.Update(authz.Policy{Version: v}); err != nil && err != authz.ErrVersion {
				t.Error(err)
			}
			if d, err := e.Decide(t.Context(), request); err != nil || d.Allowed {
				t.Error(d, err)
			}
		})
	}
	wg.Wait()
	if d, err := e.Decide(t.Context(), request); err != nil || d.PolicyVersion != "64" || d.Allowed {
		t.Fatal(d, err)
	}
}

func settings() authz.RefreshConfig {
	return authz.RefreshConfig{Interval: time.Second, Timeout: time.Second / 2, MaxAge: 3 * time.Second}
}

func TestRefresh(t *testing.T) {
	for _, stale := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			cfg := settings()
			loads := 0
			cfg.AllowStaleOnError = stale
			cfg.Load = func(context.Context) (authz.Policy, error) {
				loads++
				switch loads {
				case 1:
					return policy(3), nil
				case 2:
					return policy(2), nil
				case 3:
					return authz.Policy{Version: 3}, nil
				case 4:
					return authz.Policy{}, errors.New("private diagnostic")
				default:
					return authz.Policy{Version: 4}, nil
				}
			}
			r, err := authz.NewRefresher(cfg)
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			if d, err := r.Decide(ctx, request); err != authz.ErrUnavailable || d.Allowed {
				t.Fatal(d, err)
			}
			if err := r.Start(ctx); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if err := r.Start(ctx); err == nil {
				t.Fatal("double start")
			}
			first := r.Status()
			for i := 1; i <= 3; i++ {
				time.Sleep(time.Second)
				synctest.Wait()
				status := r.Status()
				if status.LastSuccess != first.LastSuccess || status.Failures != uint64(i) || status.Ready != (stale && i < 3) {
					t.Fatal(status)
				}
				if i < 3 && status.LastError != authz.ErrVersion || i == 3 && status.LastError != authz.ErrUnavailable {
					t.Fatal(status)
				}
				d, err := r.Decide(ctx, request)
				if d.Allowed != status.Ready || (err == nil) != status.Ready {
					t.Fatal(d, err)
				}
			}
			time.Sleep(time.Second)
			synctest.Wait()
			if s := r.Status(); !s.Ready || s.Version != 4 || s.LastError != nil {
				t.Fatal(s)
			}
			for range 2 {
				if err := r.Stop(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if r.Status().Ready {
				t.Fatal("ready after stop")
			}
		})
	}
}

func TestStartStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := settings()
		if _, err := authz.NewRefresher(cfg); err == nil {
			t.Fatal("nil loader")
		}
		cfg.Load = func(ctx context.Context) (authz.Policy, error) { <-ctx.Done(); return policy(1), nil }
		r, err := authz.NewRefresher(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Start(t.Context()); err != context.DeadlineExceeded {
			t.Fatal(err)
		}
		if r.Status().Ready {
			t.Fatal("published after timeout")
		}
		wait := make(chan struct{})
		calls := 0
		cfg.Load = func(ctx context.Context) (authz.Policy, error) {
			calls++
			if calls == 2 {
				<-wait
			}
			return policy(1), nil
		}
		r, err = authz.NewRefresher(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(1500 * time.Millisecond)
		synctest.Wait()
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()
		if err := r.Stop(ctx); err != context.DeadlineExceeded {
			t.Fatal(err)
		}
		if r.Status().Ready {
			t.Fatal("still ready")
		}
		close(wait)
		if err := r.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}

func BenchmarkDecide(b *testing.B) {
	engine, err := authz.New(policy(1))
	if err != nil {
		b.Fatal(err)
	}
	for _, name := range []string{"guide", "private", "locked"} {
		b.Run(name, func(b *testing.B) {
			q := request
			q.Name = name
			ctx := b.Context()
			b.ReportAllocs()
			for b.Loop() {
				if d, err := engine.Decide(ctx, q); err != nil || d.Allowed != (name == "guide") {
					b.Fatal(d, err)
				}
			}
		})
	}
}

type delayedTimer struct {
	context.Context
	at time.Time
}

func (c delayedTimer) Deadline() (time.Time, bool) { return c.at, true }

func TestRefreshBeforeTimerNotification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := settings()
		cfg.Load = func(ctx context.Context) (authz.Policy, error) {
			time.Sleep(time.Millisecond)
			return policy(1), ctx.Err()
		}
		r, err := authz.NewRefresher(cfg)
		if err != nil {
			t.Fatal(err)
		}
		ctx := delayedTimer{t.Context(), time.Now().Add(time.Millisecond)}
		if err := r.Start(ctx); err != context.DeadlineExceeded || r.Status().Ready || r.Status().Version != 0 {
			t.Fatal(err, r.Status())
		}
	})
}
