package jwt

import (
	"context"
	"crypto/ed25519"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	lib "github.com/golang-jwt/jwt/v5"
	"github.com/norastack/gobase/authn"
)

func setup(t *testing.T) (Config, ed25519.PublicKey, ed25519.PrivateKey, *Signer, *Verifier) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Issuer: "issuer", Audience: "service", Purpose: "access", TTL: time.Minute}
	s, err := NewSigner(cfg, priv)
	if err != nil {
		t.Fatal(err)
	}
	store, err := authn.NewMemoryRevocations(128, nil)
	if err != nil {
		t.Fatal(err)
	}
	v, err := NewVerifier(cfg, pub, Revocation{Store: store, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return cfg, pub, priv, s, v
}

func TestConfig(t *testing.T) {
	cfg, pub, priv, s, v := setup(t)
	var missing *authn.MemoryRevocations
	for _, rev := range []Revocation{{}, {Store: missing, Timeout: time.Second}, {Store: v.rev.Store}, {Disabled: true, Timeout: time.Second}} {
		if _, err := NewVerifier(cfg, pub, rev); err != ErrConfig {
			t.Fatal(err)
		}
	}
	for _, bad := range []Config{{}, {Issuer: "iss", Audience: "a", TTL: time.Minute}, {Issuer: "iss", Audience: "a", Purpose: "x", TTL: time.Millisecond}} {
		if _, err := NewSigner(bad, priv); err != ErrConfig {
			t.Fatal(err)
		}
	}
	if _, err := NewSigner(cfg, nil); err != ErrConfig {
		t.Fatal(err)
	}
	if _, err := NewVerifier(cfg, nil, v.rev); err != ErrConfig {
		t.Fatal(err)
	}
	clear(pub)
	clear(priv)
	raw, err := s.Issue(t.Context(), "sample")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Verify(t.Context(), raw); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Issue(t.Context(), " "); err != authn.ErrInvalid {
		t.Fatal(err)
	}
}

func TestClaims(t *testing.T) {
	cfg, pub, priv, s, v := setup(t)
	now := time.Now().Truncate(time.Second)
	base := claims{RegisteredClaims: lib.RegisteredClaims{
		Issuer: cfg.Issuer, Subject: "sample", ID: "id", Audience: lib.ClaimStrings{cfg.Audience}, IssuedAt: lib.NewNumericDate(now), NotBefore: lib.NewNumericDate(now), ExpiresAt: lib.NewNumericDate(now.Add(cfg.TTL)),
	}, Purpose: cfg.Purpose}
	issue := func(c claims) string {
		t.Helper()
		raw, err := lib.NewWithClaims(lib.SigningMethodEdDSA, c).SignedString(priv)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for _, mutate := range []func(*claims){
		func(c *claims) { c.Subject = " " }, func(c *claims) { c.ID = "" }, func(c *claims) { c.Purpose = "refresh" }, func(c *claims) { c.Issuer = "elsewhere" },
		func(c *claims) { c.Audience = nil }, func(c *claims) { c.Audience = lib.ClaimStrings{cfg.Audience, "other"} },
		func(c *claims) { c.ExpiresAt = nil }, func(c *claims) { c.IssuedAt = nil }, func(c *claims) { c.NotBefore = nil },
		func(c *claims) { c.NotBefore = lib.NewNumericDate(now.Add(time.Hour)) },
		func(c *claims) { c.ExpiresAt = lib.NewNumericDate(now.Add(time.Hour)) },
	} {
		c := base
		mutate(&c)
		if p, err := v.Verify(t.Context(), issue(c)); err == nil || p != (authn.Principal{}) {
			t.Fatalf("unexpected result %v %v", p, err)
		}
	}
	raw, err := s.Issue(t.Context(), "sample")
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, _, other := setup(t)
	if _, err := other.Verify(t.Context(), raw); err != authn.ErrInvalid {
		t.Fatal(err)
	}
	if err := other.Revoke(t.Context(), raw); err != authn.ErrInvalid {
		t.Fatal(err)
	}
	cfg.Now = func() time.Time { return now.Add(cfg.TTL) }
	expired, err := NewVerifier(cfg, pub, Revocation{Disabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := expired.Verify(t.Context(), issue(base)); err != authn.ErrExpired {
		t.Fatal(err)
	}
	if err := expired.Revoke(t.Context(), raw); err != ErrDisabled {
		t.Fatal(err)
	}
	for _, bad := range []string{"", raw + "\n", strings.Repeat("a", MaxTokenBytes+1), "invalid"} {
		if _, err := v.Verify(t.Context(), bad); err != authn.ErrInvalid {
			t.Fatal(err)
		}
	}
}

type failedStore struct{ lookup func(context.Context) error }

func (f failedStore) Revoked(ctx context.Context, _, _, _ string) (bool, error) {
	return false, f.lookup(ctx)
}
func (f failedStore) Revoke(ctx context.Context, _, _, _ string, _ time.Time) error {
	return f.lookup(ctx)
}

func TestStoreFailure(t *testing.T) {
	cfg, pub, _, s, _ := setup(t)
	raw, err := s.Issue(t.Context(), "subject")
	if err != nil {
		t.Fatal(err)
	}
	for _, lookup := range []func(context.Context) error{
		func(context.Context) error { return errors.New("sensitive backend error") },
		func(ctx context.Context) error { <-ctx.Done(); return nil },
	} {
		v, err := NewVerifier(cfg, pub, Revocation{Store: failedStore{lookup}, Timeout: time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		if p, err := v.Verify(t.Context(), raw); p != (authn.Principal{}) || err != authn.ErrUnavailable {
			t.Fatal(p, err)
		}
		if err := v.Revoke(t.Context(), raw); !errors.Is(err, authn.ErrUnavailable) {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	v, err := NewVerifier(cfg, pub, Revocation{Store: failedStore{func(context.Context) error { cancel(); return nil }}, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Verify(ctx, raw); err != context.Canceled {
		t.Fatal(err)
	}
	if _, err := v.Verify(ctx, raw); err != context.Canceled {
		t.Fatal(err)
	}
	if _, err := s.Issue(ctx, "subject"); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestConcurrent(t *testing.T) {
	_, _, _, s, v := setup(t)
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			ctx := t.Context()
			raw, err := s.Issue(ctx, "subject")
			if err != nil {
				t.Error(err)
				return
			}
			p, err := v.Verify(ctx, raw)
			if err != nil || p.Subject != "subject" || p.TokenID == "" {
				t.Error(p, err)
				return
			}
			for range 2 {
				if err := v.Revoke(ctx, raw); err != nil {
					t.Error(err)
				}
			}
			if p, err := v.Verify(ctx, raw); err != authn.ErrRevoked || p != (authn.Principal{}) {
				t.Error(p, err)
			}
		})
	}
	wg.Wait()
}

func TestRevocationResults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg, pub, _, s, _ := setup(t)
		raw, err := s.Issue(t.Context(), "test")
		if err != nil {
			t.Fatal(err)
		}
		for _, confirmed := range []bool{true, false} {
			store := failedStore{func(ctx context.Context) error {
				<-ctx.Done()
				if confirmed {
					return nil
				}
				return ctx.Err()
			}}
			v, err := NewVerifier(cfg, pub, Revocation{Store: store, Timeout: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			err = v.Revoke(t.Context(), raw)
			if !errors.Is(err, authn.ErrUnavailable) || errors.Is(err, ErrRevokedLate) != confirmed || confirmed && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
		}
	})
}

type delayedTimer struct {
	context.Context
	at time.Time
}

func (c delayedTimer) Deadline() (time.Time, bool) { return c.at, true }

func TestLateStoreBeforeTimerNotification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg, pub, _, s, _ := setup(t)
		raw, err := s.Issue(t.Context(), "test")
		if err != nil {
			t.Fatal(err)
		}
		store := failedStore{func(ctx context.Context) error { time.Sleep(time.Millisecond); return ctx.Err() }}
		v, err := NewVerifier(cfg, pub, Revocation{Store: store, Timeout: time.Second})
		if err != nil {
			t.Fatal(err)
		}
		ctx := delayedTimer{t.Context(), time.Now().Add(time.Millisecond)}
		if p, err := v.Verify(ctx, raw); err != context.DeadlineExceeded || p != (authn.Principal{}) {
			t.Fatal(p, err)
		}
		ctx.at = time.Now().Add(time.Millisecond)
		if err := v.Revoke(ctx, raw); !errors.Is(err, ErrRevokedLate) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	})
}
