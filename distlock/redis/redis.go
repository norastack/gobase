// Package redislease supplies single-node Redis leases for distlock.
// It does not make replication or failover linearizable.
package redislease

import (
	"context"
	"strings"
	"time"

	"github.com/norastack/gobase/distlock"
	"github.com/redis/go-redis/v9"
)

// Backend borrows a client and reserves a key prefix.
type Backend struct {
	client *redis.Client
	prefix string
}

// New requires an explicit namespace, ContextTimeoutEnabled and disabled
// command retries (pass MaxRetries: -1 to redis.NewClient).
func New(client *redis.Client, prefix string) (*Backend, error) {
	if client == nil || strings.TrimSpace(prefix) == "" || !client.Options().ContextTimeoutEnabled || client.Options().MaxRetries != 0 {
		return nil, distlock.ErrInvalid
	}
	return &Backend{client: client, prefix: prefix}, nil
}

// Claim sets the holder and lifetime atomically if no live key exists.
func (b *Backend) Claim(ctx context.Context, key, holder string, ttl time.Duration) (bool, error) {
	if ttl < time.Millisecond || holder == "" {
		return false, distlock.ErrInvalid
	}
	return b.client.SetNX(ctx, b.prefix+key, holder, ttl).Result()
}

// PTTL <= 0 also rejects unexpectedly persistent keys and near-expiry owners.
const renew = `
if redis.call('GET',KEYS[1]) ~= ARGV[1] or redis.call('PTTL',KEYS[1]) <= 0 then return 0 end
return redis.call('PEXPIRE',KEYS[1],ARGV[2])`
const drop = `
if redis.call('GET',KEYS[1]) ~= ARGV[1] or redis.call('PTTL',KEYS[1]) <= 0 then return 0 end
return redis.call('DEL',KEYS[1])`

// Renew extends only an unexpired lease matching holder.
func (b *Backend) Renew(ctx context.Context, key, holder string, ttl time.Duration) (bool, error) {
	if ttl < time.Millisecond || holder == "" {
		return false, distlock.ErrInvalid
	}
	n, err := b.client.Eval(ctx, renew, []string{b.prefix + key}, holder, ttl.Milliseconds()).Int()
	return n == 1, err
}

// Drop deletes only an unexpired lease matching holder.
func (b *Backend) Drop(ctx context.Context, key, holder string) (bool, error) {
	if holder == "" {
		return false, distlock.ErrInvalid
	}
	n, err := b.client.Eval(ctx, drop, []string{b.prefix + key}, holder).Int()
	return n == 1, err
}
