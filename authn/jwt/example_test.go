package jwt_test

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"time"

	"github.com/norastack/gobase/authn"
	"github.com/norastack/gobase/authn/jwt"
)

func Example() {
	ctx := context.Background()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		panic(err)
	}
	cfg := jwt.Config{Issuer: "issuer", Audience: "api", Purpose: "access", TTL: time.Minute}
	s, err := jwt.NewSigner(cfg, priv)
	if err != nil {
		panic(err)
	}
	store, err := authn.NewMemoryRevocations(100, nil)
	if err != nil {
		panic(err)
	}
	v, err := jwt.NewVerifier(cfg, pub, jwt.Revocation{Store: store, Timeout: time.Second})
	if err != nil {
		panic(err)
	}
	raw, err := s.Issue(ctx, "reader")
	if err != nil {
		panic(err)
	}
	p, err := v.Verify(ctx, raw)
	if err != nil {
		panic(err)
	}
	fmt.Println(p.Subject)
	if err := v.Revoke(ctx, raw); err != nil {
		panic(err)
	}
	_, err = v.Verify(ctx, raw)
	fmt.Println(errors.Is(err, authn.ErrRevoked))
	// Output:
	// reader
	// true
}
