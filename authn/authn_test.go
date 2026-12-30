package authn_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/norastack/gobase/authn"
)

func ExampleBearer() {
	h := http.Header{}
	h.Set("Authorization", "Bearer sample")
	token, err := authn.Bearer(h.Values("Authorization")...)
	fmt.Println(token == "sample", err)
	// Output: true <nil>
}

func TestBearer(t *testing.T) {
	if _, err := authn.Bearer(); !errors.Is(err, authn.ErrMissing) {
		t.Fatal(err)
	}
	for _, values := range [][]string{{""}, {"basic sample"}, {"Bearer"}, {"Bearer =", "Bearer x"}, {"Bearer a", "Bearer b"}, {"Bearer a b"}, {"Bearer x=y"}, {"Bearer =="}, {"Bearer a,b"}, {"Bearer x\r\n"}, {"Bearer\tx"}, {"Bearer 世界"}} {
		if token, err := authn.Bearer(values...); err != authn.ErrInvalid || token != "" {
			t.Fatalf("%q: %q, %v", values, token, err)
		}
	}
	if token, err := authn.Bearer("bEARER   a-B.c_~+/=="); token != "a-B.c_~+/==" || err != nil {
		t.Fatal(token, err)
	}
}

func TestMemory(t *testing.T) {
	if _, err := authn.NewMemoryRevocations(0, nil); err == nil {
		t.Fatal("missing capacity")
	}
	now := time.Unix(100, 0)
	m, err := authn.NewMemoryRevocations(1, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for _, ttl := range []time.Duration{10, 5} {
		if err := m.Revoke(ctx, "a", "access", "id", now.Add(ttl)); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(5)
	if hit, err := m.Revoked(ctx, "a", "access", "id"); err != nil || !hit {
		t.Fatal(hit, err)
	}
	if hit, _ := m.Revoked(ctx, "a", "refresh", "id"); hit {
		t.Fatal("cross-purpose lookup")
	}
	if hit, _ := m.Revoked(ctx, "b", "access", "id"); hit {
		t.Fatal("cross-issuer lookup")
	}
	if err := m.Revoke(ctx, "a", "access", "new", now.Add(5)); err != authn.ErrUnavailable {
		t.Fatal(err)
	}
	now = now.Add(5)
	if err := m.Revoke(ctx, "a", "access", "new", now.Add(5)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(5)
	if hit, _ := m.Revoked(ctx, "a", "access", "new"); hit {
		t.Fatal("expired")
	}
	if err := m.Revoke(ctx, "a", "access", "id", now); err != nil {
		t.Fatal(err)
	}
	if err := m.Revoke(ctx, "a", "access", "", now); err != authn.ErrInvalid {
		t.Fatal(err)
	}
	if _, err := m.Revoked(ctx, "a", "", "id"); err != authn.ErrInvalid {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := m.Revoke(canceled, "a", "access", "id", now); err != context.Canceled {
		t.Fatal(err)
	}
	if _, err := m.Revoked(canceled, "a", "access", "id"); err != context.Canceled {
		t.Fatal(err)
	}
}
