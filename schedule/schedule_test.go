package schedule_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/norastack/gobase/schedule"
)

func ExampleNew() {
	s, err := schedule.New(schedule.Config{Location: time.UTC, MaxConcurrent: 2})
	if err != nil {
		panic(err)
	}
	done := make(chan struct{}, 1)
	err = s.Add(schedule.Job{Name: "daily", Spec: "0 0 * * *", Run: func(context.Context) error { done <- struct{}{}; return nil }})
	if err != nil {
		panic(err)
	}
	ctx := context.Background()
	if err := s.Start(ctx); err != nil {
		panic(err)
	}
	if err := s.Trigger("daily"); err != nil {
		panic(err)
	}
	<-done
	s.Drain()
	fmt.Println(s.Stop(ctx))
	// Output: <nil>
}

func scheduler(t *testing.T) *schedule.Scheduler {
	s, err := schedule.New(schedule.Config{Location: time.UTC, MaxConcurrent: 2})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestUpdateDuringRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := scheduler(t)
		wait := make(chan struct{})
		old := schedule.Job{Name: "job", Spec: "* * * * *", Run: func(context.Context) error { <-wait; return nil }}
		must(t, s.Add(old))
		if err := s.Add(old); err != schedule.ErrDuplicate {
			t.Fatal(err)
		}
		if err := s.Trigger("job"); err != schedule.ErrState {
			t.Fatal(err)
		}
		must(t, s.Start(t.Context()))
		synctest.Wait()
		time.Sleep(time.Minute)
		synctest.Wait()
		if s.List()[0].Running != 1 {
			t.Fatal(s.List())
		}
		invalid := old
		for _, spec := range []string{"invalid", "TZ=UTC", "0 0 31 2 *", "0 0 0 * * *"} {
			invalid.Spec = spec
			if err := s.Update(invalid); err != schedule.ErrConfig {
				t.Fatal(spec, err)
			}
			if s.List()[0].Spec != old.Spec {
				t.Fatal("lost original")
			}
		}
		replacement := old
		replacement.Spec = "*/2 * * * *"
		ran := false
		replacement.Run = func(context.Context) error { ran = true; return errors.New("failed") }
		must(t, s.Update(replacement))
		snapshots := s.List()
		snapshots[0].Name = "changed"
		if s.List()[0].Name != "job" {
			t.Fatal("mutable snapshot")
		}
		if err := s.Trigger("job"); err != schedule.ErrBusy {
			t.Fatal(err)
		}
		close(wait)
		synctest.Wait()
		must(t, s.Trigger("job"))
		synctest.Wait()
		if stats := s.List()[0]; !ran || stats.Failed != 1 || stats.Skipped != 1 || stats.Started != 1 {
			t.Fatal(stats)
		}
		replacement.Run = func(context.Context) error { panic("private error") }
		must(t, s.Update(replacement))
		must(t, s.Trigger("job"))
		synctest.Wait()
		if stats := s.List()[0]; stats.Panics != 1 || stats.Failed != 1 {
			t.Fatal(stats)
		}
		must(t, s.Remove("job"))
		if err := s.Remove("job"); err != schedule.ErrMissing {
			t.Fatal(err)
		}
		if err := s.Trigger("job"); err != schedule.ErrMissing {
			t.Fatal(err)
		}
		if err := s.Update(old); err != schedule.ErrMissing {
			t.Fatal(err)
		}
		must(t, s.Stop(t.Context()))
	})
}

func TestBoundedDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := scheduler(t)
		wait := make(chan struct{})
		job := schedule.Job{Name: "job", Spec: "* * * * *", Overlap: schedule.Parallel, Run: func(ctx context.Context) error { <-ctx.Done(); <-wait; return ctx.Err() }}
		must(t, s.Add(job))
		must(t, s.Start(t.Context()))
		if err := s.Start(t.Context()); err != schedule.ErrState {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 50 {
			wg.Go(func() {
				if err := s.Trigger("job"); err != nil && err != schedule.ErrBusy {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if stats := s.List()[0]; stats.Running != 2 || stats.Skipped != 48 {
			t.Fatal(stats)
		}
		must(t, s.Remove("job"))
		s.Drain()
		if err := s.Trigger("job"); err != schedule.ErrState {
			t.Fatal(err)
		}
		if err := s.Update(job); err != schedule.ErrState {
			t.Fatal(err)
		}
		if err := s.Remove("job"); err != schedule.ErrState {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		err := s.Stop(ctx)
		var stop *schedule.StopError
		if !errors.As(err, &stop) || !errors.Is(err, context.DeadlineExceeded) || stop.Running["job"] != 2 {
			t.Fatal(err)
		}
		close(wait)
		must(t, s.Stop(t.Context()))
		must(t, s.Stop(t.Context()))
	})
}

func TestLifecycle(t *testing.T) {
	if _, err := schedule.New(schedule.Config{}); err != schedule.ErrConfig {
		t.Fatal(err)
	}
	s := scheduler(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Start(ctx); err != context.Canceled {
		t.Fatal(err)
	}
	must(t, s.Stop(t.Context()))
}

func TestSecondsAndInterval(t *testing.T) {
	for _, tc := range []struct {
		seconds bool
		spec    string
	}{{true, "*/2 * * * * *"}, {true, "@every 2s"}, {false, "@every 2s"}} {
		synctest.Test(t, func(t *testing.T) {
			s, err := schedule.New(schedule.Config{Location: time.UTC, MaxConcurrent: 1, Seconds: tc.seconds})
			must(t, err)
			calls := 0
			job := schedule.Job{Name: "test", Run: func(context.Context) error { calls++; return nil }}
			for _, bad := range []string{"@every 1.5s", "@every 500ms", "@every -1s", "@every 0s", "@every x", "@hourly"} {
				job.Spec = bad
				if err := s.Add(job); err != schedule.ErrConfig {
					t.Fatal(bad, err)
				}
			}
			if tc.seconds {
				job.Spec = "* * * * *"
				if err := s.Add(job); err != schedule.ErrConfig {
					t.Fatal(err)
				}
			}
			job.Spec = tc.spec
			must(t, s.Add(job))
			must(t, s.Start(t.Context()))
			synctest.Wait()
			for range 2 {
				time.Sleep(2 * time.Second)
				synctest.Wait()
			}
			if calls != 2 {
				t.Fatal(calls)
			}
			must(t, s.Stop(t.Context()))
			time.Sleep(3 * time.Second)
			if calls != 2 {
				t.Fatal("trigger after stop")
			}
		})
	}
}
