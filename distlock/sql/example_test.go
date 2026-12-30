package sqllease_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	sqllease "github.com/norastack/gobase/distlock/sql"
)

func ExampleBackend_Acquire() {
	// Opening a lazy handle does not dial. Cancellation prevents any SQL.
	db, err := sql.Open("pgx", "postgres://127.0.0.1/example")
	if err != nil {
		panic(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			panic(err)
		}
	}()
	backend, err := sqllease.New(db, sqllease.Postgres)
	if err != nil {
		panic(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	lease, err := backend.Acquire(ctx, "invoice:1", time.Second)
	fmt.Println(lease == nil, errors.Is(err, context.Canceled))
	// Output: true true
}
