// Package authn defines transport-independent identity and revocation contracts.
// Successful authentication does not imply permission to perform an action.
package authn

import (
	"context"
	"errors"
	"strings"
	"time"
)

var (
	ErrMissing     = errors.New("authn: missing credentials")
	ErrInvalid     = errors.New("authn: invalid credentials")
	ErrExpired     = errors.New("authn: expired credentials")
	ErrRevoked     = errors.New("authn: revoked credentials")
	ErrUnavailable = errors.New("authn: revocation status unavailable")
)

// Principal is the verified, public subset of an identity. Subject is local to Issuer.
type Principal struct {
	Issuer, Subject, Purpose, TokenID string
	ExpiresAt                         time.Time
}

// Verifier returns a zero Principal on any error.
type Verifier interface {
	Verify(context.Context, string) (Principal, error)
}

// Revocations stores identifiers, never credentials. Revoke must be idempotent,
// never shorten retention, and keep the entry until the supplied expiration.
// Implementations must honor cancellation. The caller owns the store.
type Revocations interface {
	Revoked(ctx context.Context, issuer, purpose, id string) (bool, error)
	Revoke(ctx context.Context, issuer, purpose, id string, until time.Time) error
}

// Bearer accepts Header.Values("Authorization")... and requires exactly one
// RFC 6750 Bearer credential. It does not verify the returned token.
func Bearer(values ...string) (string, error) {
	if len(values) == 0 {
		return "", ErrMissing
	}
	if len(values) != 1 {
		return "", ErrInvalid
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	token = strings.TrimLeft(token, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(scheme) != len("Bearer") || token == "" || token[0] == '=' {
		return "", ErrInvalid
	}
	for _, c := range strings.TrimRight(token, "=") {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-._~+/", c) {
			continue
		}
		return "", ErrInvalid
	}
	return token, nil
}
