package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/norastack/gobase/sqlpool"
	"github.com/norastack/gobase/sqlpool/postgres"
)

func ExampleOpen() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Demonstrate cancellation without connecting to a server.
	db, err := postgres.Open(ctx, "postgres://app@[::1]:5432/example", sqlpool.Config{MaxOpen: 2, MaxIdle: 1, PingTimeout: time.Second})
	fmt.Println(db == nil, errors.Is(err, context.Canceled))
	// Output: true true
}

func TestRejectInvalid(t *testing.T) {
	for _, dsn := range []string{"", "postgres://%CANARY@/db?port=invalid"} {
		t.Run("dsn", func(t *testing.T) {
			t.Parallel()
			db, err := postgres.Open(t.Context(), dsn, sqlpool.Config{MaxOpen: 1, PingTimeout: time.Second})
			if err == nil || db != nil || strings.Contains(err.Error(), "CANARY") {
				t.Fatal("invalid DSN or diagnostic")
			}
		})
	}
	if db, err := postgres.Open(t.Context(), "postgres://app@[::1]:5432/example", sqlpool.Config{}); err == nil || db != nil {
		t.Fatal("invalid limits")
	}
}
