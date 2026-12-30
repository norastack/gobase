package distlock_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/norastack/gobase/distlock"
	redislease "github.com/norastack/gobase/distlock/redis"
	sqllease "github.com/norastack/gobase/distlock/sql"
	"github.com/norastack/gobase/redisclient"
	"github.com/norastack/gobase/sqlpool"
	"github.com/norastack/gobase/sqlpool/mysql"
	"github.com/norastack/gobase/sqlpool/postgres"
	"github.com/redis/go-redis/v9"
)

func TestBackends(t *testing.T) {
	for _, env := range []string{"GOBASE_MYSQL_DSN", "GOBASE_POSTGRES_DSN", "GOBASE_REDIS_ADDR"} {
		t.Run(env, func(t *testing.T) {
			t.Parallel()
			endpoint := os.Getenv(env)
			if endpoint == "" {
				t.Skip("requires isolated backend")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			if env == "GOBASE_REDIS_ADDR" {
				c, err := redisclient.Open(ctx, &redis.Options{Addr: endpoint, MaxRetries: -1}, time.Second)
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := c.Close(); err != nil {
						t.Error(err)
					}
				}()
				b, err := redislease.New(c, "test:")
				if err != nil {
					t.Fatal(err)
				}
				verifyBackend(t, ctx, b)
				return
			}
			dialect, open := sqllease.MySQL, mysql.Open
			if env == "GOBASE_POSTGRES_DSN" {
				dialect, open = sqllease.Postgres, postgres.Open
			}
			db, err := open(ctx, endpoint, sqlpool.Config{MaxOpen: 16, MaxIdle: 4, PingTimeout: time.Second})
			if err != nil {
				t.Fatal("failed to open pool")
			}
			defer func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			}()
			b, err := sqllease.New(db, dialect)
			if err != nil {
				t.Fatal(err)
			}
			if err = b.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			verifyBackend(t, ctx, b)
			verifyGuard(t, ctx, b, db, dialect)
		})
	}
}

func verifyBackend(t *testing.T, ctx context.Context, b distlock.Backend) {
	t.Helper()
	key := rand.Text()
	wins := make(chan *distlock.Lease, 16)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			l, err := distlock.Acquire(ctx, b, key, time.Second)
			if err == nil {
				wins <- l
			} else if !errors.Is(err, distlock.ErrBusy) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	close(wins)
	if n := len(wins); n != 1 {
		for l := range wins {
			_ = l.Release(ctx)
		}
		t.Fatalf("acquired %d times", n)
	}
	owner := <-wins
	defer func() { _ = owner.Release(ctx) }()
	// A low-level claim simulates a paused holder with no renewal worker.
	paused := rand.Text()
	if ok, err := b.Claim(ctx, paused, "first", time.Second); err != nil || !ok {
		t.Fatal("initial claim", err)
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := distlock.Acquire(ctx, b, key, time.Second); !errors.Is(err, distlock.ErrBusy) {
		t.Fatal("failed to renew past TTL", err)
	}
	if err := owner.Release(ctx); err != nil {
		t.Fatal(err)
	}
	if ok, err := b.Renew(ctx, paused, "first", time.Second); ok || err != nil {
		t.Fatal("revived expired lease", err)
	}
	if ok, err := b.Claim(ctx, paused, "second", time.Second); !ok || err != nil {
		t.Fatal("no takeover", err)
	}
	if ok, err := b.Renew(ctx, paused, "first", time.Second); ok || err != nil {
		t.Fatal("stale renewal", err)
	}
	if ok, err := b.Drop(ctx, paused, "first"); ok || err != nil {
		t.Fatal("stale removal", err)
	}
	if ok, err := b.Drop(ctx, paused, "second"); !ok || err != nil {
		t.Fatal("missing successor", err)
	}
}

func verifyGuard(t *testing.T, ctx context.Context, b *sqllease.Backend, db *sql.DB, dialect sqllease.Dialect) {
	t.Helper()
	key := rand.Text()
	a, err := b.Acquire(ctx, key, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Release(ctx) }()
	bind := "?"
	if dialect == sqllease.Postgres {
		bind = "$1"
	}

	table := "guard_" + strings.ToLower(rand.Text())
	if _, err = db.ExecContext(ctx, "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if _, err := db.ExecContext(cleanup, "DROP TABLE "+table); err != nil {
			t.Error(err)
		}
	}()
	insert := func(tx *sql.Tx, id int) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO "+table+" (id) VALUES ("+bind+")", id)
		return err
	}
	check := func(n, sum int) {
		t.Helper()
		var count, total int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*), SUM(id) FROM "+table).Scan(&count, &total); err != nil || count != n || total != sum {
			t.Fatalf("expected %d rows sum %d, got %d sum %d, error %v", n, sum, count, total, err)
		}
	}
	if err = a.WithinTx(ctx, func(tx *sql.Tx) error { return insert(tx, 1) }); err != nil {
		t.Fatal(err)
	}
	check(1, 1)
	rejected := errors.New("abort after write")
	if err = a.WithinTx(ctx, func(tx *sql.Tx) error {
		if err := insert(tx, 2); err != nil {
			return err
		}
		return rejected
	}); !errors.Is(err, rejected) {
		t.Fatal(err)
	}
	check(1, 1)
	if _, err = db.ExecContext(ctx, "UPDATE gobase_leases SET expires_ms=0 WHERE resource="+bind, key); err != nil {
		t.Fatal(err)
	}
	successor, err := b.Acquire(ctx, key, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = successor.Release(ctx) }()
	ran := false
	if err = a.WithinTx(ctx, func(tx *sql.Tx) error { ran = true; return insert(tx, 3) }); ran || !errors.Is(err, distlock.ErrLost) {
		t.Fatal("authorized previous owner", err)
	}
	if !errors.Is(a.Err(), distlock.ErrLost) {
		t.Fatal("loss not signaled")
	}
	if err = a.Release(ctx); !errors.Is(err, distlock.ErrLost) {
		t.Fatal(err)
	}
	if err = successor.WithinTx(ctx, func(tx *sql.Tx) error { return insert(tx, 4) }); err != nil {
		t.Fatal(err)
	}
	check(2, 5)
	if err := successor.Release(ctx); err != nil {
		t.Fatal(err)
	}
	// Simulate an in-flight operation that outlives the lease. The callback
	// holds the lease row, so the renewal worker cannot extend its ownership.
	paused, err := b.Acquire(ctx, key, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = paused.Release(ctx) }()
	err = paused.WithinTx(ctx, func(tx *sql.Tx) error {
		if err := insert(tx, 8); err != nil {
			return err
		}
		time.Sleep(1100 * time.Millisecond)
		return nil
	})
	if !errors.Is(err, distlock.ErrLost) {
		t.Fatal("expired transaction", err)
	}
	check(2, 5)
	if err = paused.Release(ctx); !errors.Is(err, distlock.ErrLost) {
		t.Fatal(err)
	}
	replacement, err := b.Acquire(ctx, key, 5*time.Second)
	if err != nil {
		t.Fatal("takeover after rollback", err)
	}
	if err = replacement.Release(ctx); err != nil {
		t.Fatal(err)
	}
}
