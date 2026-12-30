package redislease_test

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/norastack/gobase/distlock"
	redislease "github.com/norastack/gobase/distlock/redis"
	"github.com/redis/go-redis/v9"
)

func ExampleNew() {
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", MaxRetries: -1, ContextTimeoutEnabled: true})
	defer func() {
		if err := client.Close(); err != nil {
			panic(err)
		}
	}()
	backend, err := redislease.New(client, "app:leases:")
	if err != nil {
		panic(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = distlock.Acquire(ctx, backend, "import", time.Second)
	fmt.Println(errors.Is(err, context.Canceled))
	// Output: true
}
