package retry_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/norastack/gobase/retry"
)

func ExampleDo() {
	temporary := errors.New("temporary")
	policy, err := retry.Exponential(3, retry.Backoff{Initial: time.Millisecond, Max: time.Second, Jitter: 1}, func(err error) bool { return errors.Is(err, temporary) })
	if err != nil {
		panic(err)
	}
	calls := 0
	err = retry.Do(context.Background(), policy, func(context.Context) error {
		calls++
		if calls == 1 {
			return temporary
		}
		return nil
	})
	fmt.Println(calls, err)
	// Output: 2 <nil>
}

func TestDo(t *testing.T) {
	cause := errors.New("cause")
	calls := 0
	fail := func(context.Context) error { calls++; return cause }
	for _, p := range []retry.Policy{{}, {MaxAttempts: 2}} {
		if err := retry.Do(t.Context(), p, fail); err != retry.ErrConfig || calls != 0 {
			t.Fatal(calls, err)
		}
	}
	p := retry.Policy{MaxAttempts: 2, Next: func(i int, e error) (time.Duration, bool) {
		if i != 1 || e != cause {
			t.Fatal(i, e)
		}
		return -1, true
	}}
	if err := retry.Do(t.Context(), p, fail); !errors.Is(err, cause) || !errors.Is(err, retry.ErrConfig) || calls != 1 {
		t.Fatal(calls, err)
	}
	p.Next = func(int, error) (time.Duration, bool) { return 0, false }
	if err := retry.Do(t.Context(), p, fail); err != cause || calls != 2 {
		t.Fatal(calls, err)
	}
	p.Next = func(int, error) (time.Duration, bool) { return 0, true }
	if err := retry.Do(t.Context(), p, fail); err != cause || calls != 4 {
		t.Fatal(calls, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := retry.Do(ctx, p, fail); err != context.Canceled || calls != 4 {
		t.Fatal(calls, err)
	}
}

func TestBackoff(t *testing.T) {
	classify := func(err error) bool { return err != nil }
	for _, b := range []retry.Backoff{{}, {Initial: 2, Max: 1}, {Initial: 1, Max: 1, Jitter: math.NaN()}, {Initial: 1, Max: 1, Jitter: 2}} {
		if _, err := retry.Exponential(1, b, classify); err != retry.ErrConfig {
			t.Fatal(err)
		}
	}
	p, err := retry.Exponential(100, retry.Backoff{Initial: 2, Max: 9}, classify)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []time.Duration{2, 4, 8, 9, 9} {
		if d, ok := p.Next(i+1, context.Canceled); !ok || d != want {
			t.Fatal(d, ok)
		}
	}
	if _, ok := p.Next(1, nil); ok {
		t.Fatal("unexpected retry")
	}
	p, err = retry.Exponential(100, retry.Backoff{Initial: 1, Max: math.MaxInt64, Jitter: 1}, classify)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			for i := 1; i < 100; i++ {
				d, ok := p.Next(i, context.Canceled)
				if !ok || d < 0 || i < 63 && d > 1<<(i-1) {
					t.Error(i, d)
				}
			}
		})
	}
	wg.Wait()
}

func TestCancelPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		calls := 0
		p := retry.Policy{MaxAttempts: 10, Next: func(int, error) (time.Duration, bool) { return time.Hour, true }}
		if err := retry.Do(ctx, p, func(context.Context) error { calls++; return errors.New("retry") }); err != context.DeadlineExceeded || calls != 1 {
			t.Fatal(calls, err)
		}
		if err := retry.Poll(ctx, time.Second, true, func(context.Context) (bool, error) { t.Fatal("canceled"); return false, nil }); err != context.DeadlineExceeded {
			t.Fatal(err)
		}
		if err := retry.Poll(t.Context(), 0, false, nil); err != retry.ErrConfig {
			t.Fatal(err)
		}
		for _, immediate := range []bool{true, false} {
			calls = 0
			start := time.Now()
			err := retry.Poll(t.Context(), time.Second, immediate, func(context.Context) (bool, error) { calls++; return calls == 2, nil })
			want := 2 * time.Second
			if immediate {
				want = time.Second
			}
			if err != nil || calls != 2 || time.Since(start) != want {
				t.Fatal(calls, err, time.Since(start))
			}
		}
	})
}

type delayedTimer struct {
	context.Context
	at time.Time
}

func (c delayedTimer) Deadline() (time.Time, bool) { return c.at, true }

func TestDeadlineBeforeTimerNotification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, success := range []bool{false, true} {
			ctx := delayedTimer{t.Context(), time.Now().Add(time.Millisecond)}
			calls := 0
			p := retry.Policy{MaxAttempts: 2, Next: func(int, error) (time.Duration, bool) { return 0, true }}
			err := retry.Do(ctx, p, func(context.Context) error {
				calls++
				time.Sleep(time.Millisecond)
				if success {
					return nil
				}
				return errors.New("failed")
			})
			if calls != 1 || success && err != nil || !success && err != context.DeadlineExceeded {
				t.Fatal(calls, err)
			}
			if err := retry.Poll(ctx, time.Second, true, func(context.Context) (bool, error) { t.Fatal("poll after deadline"); return true, nil }); err != context.DeadlineExceeded {
				t.Fatal(err)
			}
		}
	})
}
