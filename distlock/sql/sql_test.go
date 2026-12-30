package sqllease_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/norastack/gobase/distlock"
	sqllease "github.com/norastack/gobase/distlock/sql"
)

func TestInvalidAndCanceled(t *testing.T) {
	if _, err := sqllease.New(nil, sqllease.Postgres); !errors.Is(err, distlock.ErrInvalid) {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", "postgres://127.0.0.1/example")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err = sqllease.New(db, "unknown"); !errors.Is(err, distlock.ErrInvalid) {
		t.Fatal(err)
	}
	for _, d := range []sqllease.Dialect{sqllease.Postgres, sqllease.MySQL} {
		t.Run(string(d), func(t *testing.T) {
			t.Parallel()
			b, err := sqllease.New(db, d)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if ok, err := b.Claim(ctx, "k", "x", time.Second); ok || !errors.Is(err, context.Canceled) {
				t.Fatal(ok, err)
			}
			if ok, err := b.Renew(ctx, "k", "", time.Second); ok || !errors.Is(err, distlock.ErrInvalid) {
				t.Fatal(ok, err)
			}
			if ok, err := b.Drop(ctx, "k", ""); ok || !errors.Is(err, distlock.ErrInvalid) {
				t.Fatal(ok, err)
			}
		})
	}
}
