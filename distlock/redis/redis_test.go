package redislease_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/norastack/gobase/distlock"
	redislease "github.com/norastack/gobase/distlock/redis"
	"github.com/redis/go-redis/v9"
)

func TestDisabledRetriesRequired(t *testing.T) {
	for _, retries := range []int{-1, 0, 2} {
		t.Run(fmt.Sprint(retries), func(t *testing.T) {
			t.Parallel()
			c := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", MaxRetries: retries, ContextTimeoutEnabled: true})
			defer func() {
				if err := c.Close(); err != nil {
					t.Error(err)
				}
			}()
			if _, err := redislease.New(c, ""); !errors.Is(err, distlock.ErrInvalid) {
				t.Fatal(err)
			}
			b, err := redislease.New(c, "test:")
			if retries != -1 {
				if !errors.Is(err, distlock.ErrInvalid) {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := b.Renew(t.Context(), "k", "x", 0); ok || !errors.Is(err, distlock.ErrInvalid) {
				t.Fatal(err)
			}
			if ok, err := b.Drop(t.Context(), "k", ""); ok || !errors.Is(err, distlock.ErrInvalid) {
				t.Fatal(err)
			}
		})
	}
}
