package errorsx_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/norastack/gobase/app"
	"github.com/norastack/gobase/errorsx"
	"github.com/norastack/gobase/log"
)

type conflict struct{ file string }

func (*conflict) Error() string { return "SYNTHETIC" }

func TestIntegration(t *testing.T) {
	root := &conflict{"private"}
	c := errorsx.Wrap(errorsx.Conflict, "Conflict.SessionBusy", root)
	if c.Error() != "Conflict" {
		t.Fatal(c)
	}
	wrapped := fmt.Errorf("operation: %w", c)
	err := errors.Join(wrapped, errorsx.New(errorsx.NotFound, "Resource.Missing"))
	var got *conflict
	if !errors.Is(err, root) || !errors.As(err, &got) || got != root {
		t.Fatal(err)
	}
	if app.ExitCode(err) != 1 || app.ExitCode(&app.UsageError{Err: err}) != 2 || app.ExitCode(errorsx.Wrap(errorsx.Unavailable, "Timeout", context.DeadlineExceeded)) != 124 {
		t.Fatal("exit codes")
	}
	var out bytes.Buffer
	l, e := log.New(log.Config{Service: "test", Output: &out})
	if e != nil {
		t.Fatal(e)
	}
	l.Errorw(err, "request")
	if e := l.Close(); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(out.String(), "SYNTHETIC") || !strings.Contains(out.String(), "Conflict.SessionBusy") {
		t.Fatal("unsafe log")
	}
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			v, ok := errorsx.Lookup(err)
			if !ok || v.Kind() != errorsx.Conflict || v.Reason() != "Conflict.SessionBusy" {
				t.Error("missing class")
			}
		})
	}
	wg.Wait()
}

type broken bool

func (b broken) Error() string { panic("SYNTHETIC") }
func (b broken) Unwrap() error {
	if b {
		panic("SYNTHETIC")
	}
	return b
}

func TestInvalidAndTypedNil(t *testing.T) {
	var typed *errorsx.Error
	if errorsx.Wrap(errorsx.NotFound, "Item", nil) != nil || typed.Unwrap() != nil || typed.Error() != "Unknown" || typed.LogCode() != "unknown" {
		t.Fatal("nil")
	}
	for _, err := range []error{nil, typed, broken(true), broken(false), errors.New("raw"), errorsx.New(230, "Bad"), errorsx.New(errorsx.Unknown, "Bad")} {
		if v, ok := errorsx.Lookup(err); ok || v != nil {
			t.Fatal("unexpected class")
		}
	}
	for _, reason := range []string{"unknown", "1Error", "a b", "a\nb", "", "私有", strings.Repeat("a", 65)} {
		if errorsx.New(errorsx.Internal, reason).LogCode() != "unknown" {
			t.Fatal("invalid reason")
		}
	}
	e := errorsx.New(errorsx.NotFound, "Item.Not-Here_2")
	if got, ok := errorsx.Lookup(errors.Join(typed, errors.Join(errors.New("untyped"), e))); !ok || got != e {
		t.Fatal("typed nil shadowed class")
	}
	if errorsx.Kind(255).String() != "Unknown" {
		t.Fatal("unknown kind")
	}
}

func ExampleLookup() {
	err := errorsx.Wrap(errorsx.Unavailable, "Storage.Busy", errors.New("driver details"))
	if e, ok := errorsx.Lookup(err); ok {
		fmt.Println(e.Kind(), e.LogCode())
	}
	// Output: Unavailable Storage.Busy
}

func TestWrapKind(t *testing.T) {
	root := errors.New("private")
	if errorsx.WrapKind(errorsx.NotFound, nil) != nil {
		t.Fatal("nil cause")
	}
	if _, ok := errorsx.Lookup(errorsx.WrapKind(255, root)); ok {
		t.Fatal("invalid kind")
	}
	e, ok := errorsx.Lookup(errorsx.WrapKind(errorsx.NotFound, root))
	if !ok || e.LogCode() != "unknown" || e.Kind() != errorsx.NotFound || !errors.Is(e, root) {
		t.Fatal(e)
	}
}

func BenchmarkLookup(b *testing.B) {
	for _, depth := range []int{0, 8, 64} {
		b.Run(fmt.Sprintf("depth%d", depth), func(b *testing.B) {
			var err error = errorsx.New(errorsx.NotFound, "Item.Missing")
			for range depth {
				err = fmt.Errorf("op: %w", err)
			}
			err = errors.Join(errors.New("other"), err)
			b.ReportAllocs()
			for b.Loop() {
				if _, ok := errorsx.Lookup(err); !ok {
					b.Fatal("missing classification")
				}
			}
		})
	}
}
