package id

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func ExampleResource() {
	resource, err := Resource(context.Background(), "order")
	fmt.Println(strings.HasPrefix(resource, "order_"), err)
	// Output: true <nil>
}

func TestFormats(t *testing.T) {
	s, err := New(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	u, err := uuid.Parse(s)
	if err != nil || u.Version() != 7 {
		t.Fatal(u.Version(), err)
	}
	if _, err := Resource(t.Context(), "a_b"); err != ErrConfig {
		t.Fatal(err)
	}
	if _, err := Short(t.Context(), 3); err != ErrConfig {
		t.Fatal(err)
	}
	if s, err := Short(t.Context(), 6); err != nil || len(s) != 6 || strings.ContainsAny(s, "OILU") {
		t.Fatal(s, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Resource(ctx, "ok"); err != context.Canceled {
		t.Fatal(err)
	}
	if _, err := Short(ctx, 4); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestSequence(t *testing.T) {
	ms := epochMillis
	state := new(nodeState)
	now := func() time.Time { return time.UnixMilli(ms) }
	g, err := reserve(1, state, now)
	if err != nil {
		t.Fatal(err)
	}
	for i := range maxSequence + 1 {
		if n, err := g.Next(t.Context()); err != nil || n != int64(4096+i) {
			t.Fatal(n, err)
		}
	}
	if n, err := g.Next(t.Context()); err != ErrCapacity || n != 0 {
		t.Fatal(n, err)
	}
	ms++
	n, err := g.Next(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ms--
	if _, err := g.Next(t.Context()); err != ErrClock {
		t.Fatal(err)
	}
	ms++
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	other, err := reserve(1, state, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	if m, err := other.Next(t.Context()); err != nil || m <= n {
		t.Fatal(m, err)
	}
	ms = epochMillis + 1<<41
	if _, err := other.Next(t.Context()); err != ErrClock {
		t.Fatal(err)
	}
}

func TestNodeLease(t *testing.T) {
	for _, n := range []uint16{0, 1024} {
		if _, err := NewNumeric(n); err != ErrConfig {
			t.Fatal(err)
		}
	}
	g, err := NewNumeric(123)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := g.Close(); err != nil {
			t.Error(err)
		}
	}()
	if _, err := NewNumeric(123); err != ErrNodeInUse {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := g.Next(ctx); err != context.Canceled {
		t.Fatal(err)
	}
	var seen sync.Map
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			var last int64
			for range 50 {
				n, err := g.Next(t.Context())
				if err != nil || n <= last || n>>12&1023 != 123 {
					t.Error(n, err)
					return
				}
				if _, duplicate := seen.LoadOrStore(n, true); duplicate {
					t.Error("duplicate")
				}
				last = n
			}
		})
	}
	wg.Wait()
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Next(t.Context()); err != ErrClosed {
		t.Fatal(err)
	}
}
