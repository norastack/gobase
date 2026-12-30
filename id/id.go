// Package id creates UUIDv7 identifiers, prefixed resource names, display
// codes and ordered per-node numbers. Storage must still enforce uniqueness.
package id

import (
	"context"
	"crypto/rand"
	"errors"
	"regexp"

	"github.com/google/uuid"
)

// ErrConfig signals invalid format, length or node settings.
var ErrConfig = errors.New("id: invalid configuration")

// New returns a canonical UUIDv7. Allocate once per logical operation.
func New(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	u, err := uuid.NewV7()
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

var resourcePrefix = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// Resource returns prefix_UUIDv7 using a lower-case, 1 to 32 byte prefix.
func Resource(ctx context.Context, prefix string) (string, error) {
	if !resourcePrefix.MatchString(prefix) {
		return "", ErrConfig
	}
	value, err := New(ctx)
	if err != nil {
		return "", err
	}
	return prefix + "_" + value, nil
}

// Short returns 4 to 32 display characters from a fixed 32-symbol alphabet.
// Codes may collide. Never use them as an authorization check or primary key.
func Short(ctx context.Context, length int) (string, error) {
	if length < 4 || length > 32 {
		return "", ErrConfig
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	b := make([]byte, length)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i, c := range b {
		b[i] = alphabet[c%32]
	}
	return string(b), nil
}
