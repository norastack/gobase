package distlock_test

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

	"github.com/norastack/gobase/distlock"
)

type mock struct {
	busy          bool
	failure       error
	extend        func(context.Context) (bool, error)
	drops, renews atomic.Int32
}

func (b *mock) Claim(context.Context, string, string, time.Duration) (bool, error) {
	return !b.busy, b.failure
}
func (b *mock) Renew(ctx context.Context, _, _ string, _ time.Duration) (bool, error) {
	b.renews.Add(1)
	if b.extend != nil {
		return b.extend(ctx)
	}
	return true, nil
}
func (b *mock) Drop(context.Context, string, string) (bool, error) { b.drops.Add(1); return true, nil }

func ExampleAcquire() {
	ctx := context.Background()
	lease, err := distlock.Acquire(ctx, &mock{}, "task:42", time.Second)
	if err != nil {
		panic(err)
	}
	// Abort work on lease.Done(). Use a fresh cleanup budget.
	cleanup, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	fmt.Println(lease.Release(cleanup))
	// Output: <nil>
}

func TestAcquireErrors(t *testing.T) {
	ctx := t.Context()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	cause := errors.New("CANARY")
	for _, tc := range []struct {
		ctx context.Context
		b   *mock
		key string
		ttl time.Duration
		err error
	}{
		{ctx, nil, "k", time.Second, distlock.ErrInvalid},
		{ctx, &mock{}, "k", time.Millisecond, distlock.ErrInvalid},
		{ctx, &mock{}, " ", time.Second, distlock.ErrInvalid},
		{ctx, &mock{busy: true}, "k", time.Second, distlock.ErrBusy},
		{ctx, &mock{failure: cause}, "k", time.Second, distlock.ErrBackend},
		{canceled, &mock{}, "k", time.Second, context.Canceled},
	} {
		l, err := distlock.Acquire(tc.ctx, tc.b, tc.key, tc.ttl)
		if l != nil || !errors.Is(err, tc.err) || strings.Contains(err.Error(), "CANARY") {
			t.Fatal(err)
		}
		if tc.err == distlock.ErrBackend && !errors.Is(err, cause) {
			t.Fatal("lost cause")
		}
	}
}

func TestReleaseOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &mock{}
		start, cancel := context.WithCancel(t.Context())
		l, err := distlock.Acquire(start, b, "k", time.Second)
		if err != nil {
			t.Fatal(err)
		}
		cancel()
		time.Sleep(2 * time.Second)
		if l.Err() != nil || b.renews.Load() < 4 {
			t.Fatal("renewal stopped too early")
		}
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() {
				if err := l.Release(t.Context()); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		<-l.Done()
		n := b.renews.Load()
		time.Sleep(time.Second)
		if l.Err() != nil || b.drops.Load() != 1 || b.renews.Load() != n {
			t.Fatal("release not serialized")
		}
	})
}

func TestLoss(t *testing.T) {
	for _, failure := range []error{nil, errors.New("CANARY")} {
		synctest.Test(t, func(t *testing.T) {
			b := &mock{extend: func(ctx context.Context) (bool, error) { return false, failure }}
			l, err := distlock.Acquire(t.Context(), b, "k", time.Second)
			if err != nil {
				t.Fatal(err)
			}
			<-l.Done()
			if !errors.Is(l.Err(), distlock.ErrLost) || strings.Contains(l.Err().Error(), "CANARY") {
				t.Fatal(l.Err())
			}
			if failure != nil && (!errors.Is(l.Err(), distlock.ErrBackend) || !errors.Is(l.Err(), failure)) {
				t.Fatal(l.Err())
			}
			if err := l.Release(t.Context()); !errors.Is(err, distlock.ErrLost) {
				t.Fatal(err)
			}
		})
	}
}

func TestLateRenewalCannotRevive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		resume := make(chan struct{})
		b := &mock{extend: func(context.Context) (bool, error) { <-resume; return true, nil }}
		l, err := distlock.Acquire(t.Context(), b, "k", time.Second)
		if err != nil {
			t.Fatal(err)
		}
		<-l.Done()
		if !errors.Is(l.Err(), distlock.ErrLost) || !errors.Is(l.Err(), context.DeadlineExceeded) {
			t.Fatal(l.Err())
		}
		close(resume)
		if err := l.Release(t.Context()); !errors.Is(err, distlock.ErrLost) {
			t.Fatal(err)
		}
		if !errors.Is(l.Err(), distlock.ErrLost) {
			t.Fatal("revived")
		}
	})
}

func TestCancelDuringRenewal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{})
		b := &mock{extend: func(ctx context.Context) (bool, error) { close(started); <-ctx.Done(); return false, ctx.Err() }}
		l, err := distlock.Acquire(t.Context(), b, "k", time.Second)
		if err != nil {
			t.Fatal(err)
		}
		<-started
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err = l.Release(ctx); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if err = l.Release(t.Context()); !errors.Is(err, context.Canceled) || b.drops.Load() != 0 {
			t.Fatal(err)
		}
	})
}

type delayed struct{ mock }

func (*delayed) Claim(context.Context, string, string, time.Duration) (bool, error) {
	time.Sleep(100 * time.Millisecond)
	return true, nil
}

// Simulate a scheduler that has not delivered the caller's earlier deadline
// yet. The backend response cannot transfer ownership after that deadline.
type laggingDeadline struct {
	context.Context
	end time.Time
}

func (ctx laggingDeadline) Deadline() (time.Time, bool) { return ctx.end, true }
func TestLateClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := laggingDeadline{t.Context(), time.Now().Add(50 * time.Millisecond)}
		b := &delayed{}
		lease, err := distlock.Acquire(ctx, b, "test", time.Second)
		if lease != nil {
			_ = lease.Release(t.Context())
			t.Fatal("accepted late claim")
		}
		if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, distlock.ErrBackend) {
			t.Fatal(err)
		}
		if b.renews.Load() != 0 || b.drops.Load() != 0 {
			t.Fatal("started background work")
		}
	})
}
