// Package redis implements authn.Revocations using a caller-owned Redis 6.2+
// client. Configure authoritative reads, persistence and no premature eviction.
package redis

import (
	"context"
	"encoding/base64"
	"errors"
	"reflect"
	"regexp"
	"time"

	driver "github.com/redis/go-redis/v9"

	"github.com/norastack/gobase/authn"
	"github.com/norastack/gobase/internal/ctxcheck"
)

// Client is implemented by go-redis Client and ClusterClient. Use direct
// commands against the authoritative node, never a queued pipeline or replica.
type Client interface {
	Get(context.Context, string) *driver.StringCmd
	Eval(context.Context, string, []string, ...any) *driver.Cmd
}

// Store holds only a borrowed client and an application-specific namespace.
type Store struct {
	client Client
	prefix string
}

var _ authn.Revocations = (*Store)(nil)
var namespace = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// New validates a namespace and borrows the configured Redis client.
func New(client Client, prefix string) (*Store, error) {
	if client == nil || !namespace.MatchString(prefix) {
		return nil, errors.New("authn/redis: invalid client or namespace")
	}
	if _, queued := client.(driver.Pipeliner); queued {
		return nil, errors.New("authn/redis: queued clients cannot verify revocation")
	}
	value := reflect.ValueOf(client)
	switch value.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func:
		if value.IsNil() {
			return nil, errors.New("authn/redis: nil client")
		}
	}
	return &Store{client: client, prefix: prefix + ":revoked:"}, nil
}

func (s *Store) key(issuer, purpose, id string) string {
	encode := base64.RawURLEncoding.EncodeToString
	return s.prefix + encode([]byte(issuer)) + ":" + encode([]byte(purpose)) + ":" + encode([]byte(id))
}

// Revoked checks for a live revocation. Backend diagnostics never reach callers.
func (s *Store) Revoked(ctx context.Context, issuer, purpose, id string) (bool, error) {
	if err := ctxcheck.Err(ctx); err != nil {
		return false, err
	}
	if issuer == "" || purpose == "" || id == "" {
		return false, authn.ErrInvalid
	}
	// Only Redis's explicit missing-key reply can grant access. An unexecuted
	// queued StringCmd instead has a zero string and nil error.
	cmd := s.client.Get(ctx, s.key(issuer, purpose, id))
	if cause := ctxcheck.Err(ctx); cause != nil {
		return false, cause
	}
	if cmd == nil {
		return false, authn.ErrUnavailable
	}
	value, err := cmd.Result()
	if err == driver.Nil {
		return false, nil
	}
	if err != nil || value == "" {
		return false, authn.ErrUnavailable
	}
	return true, nil
}

// The value is the same absolute Unix millisecond deadline as the TTL. A
// shorter concurrent write must not undo an earlier, longer revocation.
const extend = `
local old = redis.call("GET", KEYS[1])
if not old or tonumber(old) < tonumber(ARGV[1]) then
  redis.call("SET", KEYS[1], ARGV[1], "PXAT", ARGV[1])
end
return 1
`

// Revoke atomically retains the longest deadline. Rounding up to milliseconds
// prevents premature reactivation of a sub-millisecond expiration.
func (s *Store) Revoke(ctx context.Context, issuer, purpose, id string, until time.Time) error {
	if err := ctxcheck.Err(ctx); err != nil {
		return err
	}
	if issuer == "" || purpose == "" || id == "" || until.IsZero() || until.Year() > 9999 {
		return authn.ErrInvalid
	}
	if !until.After(time.Now()) {
		return nil
	}
	deadline := until.UnixMilli()
	if until.Nanosecond()%1e6 != 0 {
		deadline++
	}
	cmd := s.client.Eval(ctx, extend, []string{s.key(issuer, purpose, id)}, deadline)
	// Preserve an acknowledged write even when cancellation races the reply.
	if cmd != nil && cmd.Err() == nil && cmd.Val() == int64(1) {
		return nil
	}
	if err := ctxcheck.Err(ctx); err != nil {
		return err
	}
	return authn.ErrUnavailable
}
