// Package jwt issues and verifies a strict, single-audience Ed25519 JWT profile.
// A verifier is bound to one trusted public key, issuer, audience and purpose.
package jwt

import (
	"context"
	"crypto/ed25519"
	"errors"
	"reflect"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	lib "github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/norastack/gobase/authn"
	"github.com/norastack/gobase/internal/ctxcheck"
)

var (
	ErrConfig   = errors.New("jwt: invalid configuration")
	ErrSigning  = errors.New("jwt: signing failed")
	ErrDisabled = errors.New("jwt: revocation disabled")
	// ErrRevokedLate means the store confirmed revocation after cancellation
	// or the deadline. The write succeeded and does not need to be repeated.
	ErrRevokedLate = errors.New("jwt: revocation confirmed late")
)

// MaxTokenBytes bounds work before parsing or looking up a revocation.
const MaxTokenBytes = 8192

// Config is shared by the issuer and verifier. TTL is the issued lifetime and
// maximum accepted lifetime in whole seconds. Now defaults to time.Now and
// must be concurrency-safe when provided.
type Config struct {
	Issuer, Audience, Purpose string
	TTL                       time.Duration
	Now                       func() time.Time
}

// Revocation requires either Store and a positive Timeout, or Disabled alone.
type Revocation struct {
	Store    authn.Revocations
	Timeout  time.Duration
	Disabled bool
}

// Signer can issue credentials. Keep its private key off verification-only hosts.
type Signer struct {
	cfg Config
	key ed25519.PrivateKey
}

// Verifier implements authn.Verifier. It borrows the configured revocation store.
type Verifier struct {
	cfg    Config
	key    ed25519.PublicKey
	rev    Revocation
	parser *lib.Parser
}

var _ authn.Verifier = (*Verifier)(nil)

type claims struct {
	lib.RegisteredClaims
	Purpose string `json:"purpose"`
}

func valid(s string) bool {
	return s != "" && utf8.ValidString(s) && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (c *Config) prepare() bool {
	if c.Now == nil {
		c.Now = time.Now
	}
	return valid(c.Issuer) && valid(c.Audience) && valid(c.Purpose) && c.TTL > 0 && c.TTL%time.Second == 0
}

// NewSigner copies the Ed25519 private key. Use ed25519.GenerateKey or load a
// trusted private key from the application's key manager.
func NewSigner(cfg Config, key ed25519.PrivateKey) (*Signer, error) {
	if !cfg.prepare() || len(key) != ed25519.PrivateKeySize || !key.Equal(ed25519.NewKeyFromSeed(key.Seed())) {
		return nil, ErrConfig
	}
	return &Signer{cfg: cfg, key: append(ed25519.PrivateKey(nil), key...)}, nil
}

// Issue generates a new token ID and signs a credential valid immediately.
func (s *Signer) Issue(ctx context.Context, subject string) (string, error) {
	if err := ctxcheck.Err(ctx); err != nil {
		return "", err
	}
	if len(subject) > MaxTokenBytes || !valid(subject) {
		return "", authn.ErrInvalid
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return "", ErrSigning
	}
	now := s.cfg.Now().Truncate(time.Second)
	c := claims{RegisteredClaims: lib.RegisteredClaims{
		Issuer: s.cfg.Issuer, Audience: lib.ClaimStrings{s.cfg.Audience}, Subject: subject, ID: id.String(),
		IssuedAt: lib.NewNumericDate(now), NotBefore: lib.NewNumericDate(now), ExpiresAt: lib.NewNumericDate(now.Add(s.cfg.TTL)),
	}, Purpose: s.cfg.Purpose}
	raw, err := lib.NewWithClaims(lib.SigningMethodEdDSA, c).SignedString(s.key)
	if err != nil || len(raw) > MaxTokenBytes {
		return "", ErrSigning
	}
	if err := ctxcheck.Err(ctx); err != nil {
		return "", err
	}
	return raw, nil
}

// NewVerifier copies the public key. A zero revocation policy is rejected.
func NewVerifier(cfg Config, key ed25519.PublicKey, rev Revocation) (*Verifier, error) {
	if !cfg.prepare() || len(key) != ed25519.PublicKeySize {
		return nil, ErrConfig
	}
	if rev.Disabled {
		if rev.Store != nil || rev.Timeout != 0 {
			return nil, ErrConfig
		}
	} else {
		if rev.Store == nil || rev.Timeout <= 0 {
			return nil, ErrConfig
		}
		v := reflect.ValueOf(rev.Store)
		switch v.Kind() {
		case reflect.Pointer, reflect.Map, reflect.Func, reflect.Slice, reflect.Chan:
			if v.IsNil() {
				return nil, ErrConfig
			}
		}
	}
	parser := lib.NewParser(lib.WithValidMethods([]string{lib.SigningMethodEdDSA.Alg()}), lib.WithTimeFunc(cfg.Now),
		lib.WithIssuer(cfg.Issuer), lib.WithAudience(cfg.Audience), lib.WithIssuedAt(), lib.WithExpirationRequired(),
		lib.WithNotBeforeRequired(), lib.WithStrictDecoding())
	return &Verifier{cfg: cfg, key: append(ed25519.PublicKey(nil), key...), rev: rev, parser: parser}, nil
}

func (v *Verifier) credential(ctx context.Context, raw string) (authn.Principal, error) {
	var zero authn.Principal
	if err := ctxcheck.Err(ctx); err != nil {
		return zero, err
	}
	if raw == "" || len(raw) > MaxTokenBytes || strings.ContainsAny(raw, "\r\n") {
		return zero, authn.ErrInvalid
	}
	c := new(claims)
	token, err := v.parser.ParseWithClaims(raw, c, func(t *lib.Token) (any, error) {
		if t.Method != lib.SigningMethodEdDSA || t.Header["typ"] != "JWT" || len(t.Header) != 2 {
			return nil, authn.ErrInvalid
		}
		return v.key, nil
	})
	if err != nil {
		if errors.Is(err, lib.ErrTokenExpired) {
			return zero, authn.ErrExpired
		}
		return zero, authn.ErrInvalid
	}
	if !token.Valid || c.Purpose != v.cfg.Purpose || len(c.Audience) != 1 || !valid(c.Subject) ||
		(!valid(c.ID) && (!v.rev.Disabled || c.ID != "")) || c.IssuedAt == nil ||
		c.NotBefore.Before(c.IssuedAt.Time) || !c.NotBefore.Before(c.ExpiresAt.Time) ||
		c.ExpiresAt.After(c.IssuedAt.Add(v.cfg.TTL)) {
		return zero, authn.ErrInvalid
	}
	if err := ctxcheck.Err(ctx); err != nil {
		return zero, err
	}
	return authn.Principal{Subject: c.Subject, Issuer: c.Issuer, Purpose: c.Purpose, TokenID: c.ID, ExpiresAt: c.ExpiresAt.Time}, nil
}

// Verify validates all claims before accessing the store. Errors never include
// the token or store diagnostics. A failed lookup always denies authentication.
func (v *Verifier) Verify(ctx context.Context, raw string) (authn.Principal, error) {
	p, err := v.credential(ctx, raw)
	if err != nil {
		return authn.Principal{}, err
	}
	if !v.rev.Disabled {
		lookup, cancel := context.WithTimeout(ctx, v.rev.Timeout)
		defer cancel()
		if ctxcheck.Err(lookup) != nil {
			return authn.Principal{}, authn.ErrUnavailable
		}
		revoked, err := v.rev.Store.Revoked(lookup, p.Issuer, p.Purpose, p.TokenID)
		if cause := ctxcheck.Err(ctx); cause != nil {
			return authn.Principal{}, cause
		}
		if err != nil || ctxcheck.Err(lookup) != nil {
			return authn.Principal{}, authn.ErrUnavailable
		}
		if revoked {
			return authn.Principal{}, authn.ErrRevoked
		}
	}
	if !v.cfg.Now().Before(p.ExpiresAt) {
		return authn.Principal{}, authn.ErrExpired
	}
	if err := ctxcheck.Err(ctx); err != nil {
		return authn.Principal{}, err
	}
	return p, nil
}

// Revoke verifies the credential before recording its ID. Already expired
// tokens return authn.ErrExpired. Repeated revocations of a valid token succeed.
func (v *Verifier) Revoke(ctx context.Context, raw string) error {
	if v.rev.Disabled {
		return ErrDisabled
	}
	p, err := v.credential(ctx, raw)
	if err != nil {
		return err
	}
	write, cancel := context.WithTimeout(ctx, v.rev.Timeout)
	defer cancel()
	if ctxcheck.Err(write) != nil {
		return authn.ErrUnavailable
	}
	err = v.rev.Store.Revoke(write, p.Issuer, p.Purpose, p.TokenID, p.ExpiresAt)
	if cause := ctxcheck.Err(write); cause != nil {
		if err == nil {
			return errors.Join(ErrRevokedLate, authn.ErrUnavailable, cause)
		}
		if parent := ctxcheck.Err(ctx); parent != nil {
			return parent
		}
	}
	if err != nil {
		return authn.ErrUnavailable
	}
	return nil
}
