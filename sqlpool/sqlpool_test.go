package sqlpool_test

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/norastack/gobase/sqlpool"
)

type connector struct {
	driver.Connector
	connectErr, closeErr          error
	ping                          func(context.Context) error
	connects, closedConns, closed atomic.Int32
}

func (c *connector) Connect(context.Context) (driver.Conn, error) {
	c.connects.Add(1)
	if c.connectErr != nil {
		return nil, c.connectErr
	}
	return &conn{connector: c}, nil
}
func (c *connector) Close() error { c.closed.Add(1); return c.closeErr }

type conn struct {
	driver.Conn
	connector *connector
}

func (c *conn) Ping(ctx context.Context) error {
	if ping := c.connector.ping; ping != nil {
		return ping(ctx)
	}
	return nil
}
func (c *conn) Close() error { c.connector.closedConns.Add(1); return nil }

func ExampleOpen() {
	// Supply a fresh driver connector for each pool.
	db, err := sqlpool.Open(context.Background(), &connector{}, sqlpool.Config{
		MaxOpen: 4, MaxIdle: 1, PingTimeout: time.Second,
	})
	if err != nil {
		panic(err)
	}

	fmt.Println(db.Stats().MaxOpenConnections)
	if err := db.Close(); err != nil {
		panic(err)
	}
	// Output: 4
}

func TestValidationBeforeAcquisition(t *testing.T) {
	cfg := sqlpool.Config{MaxOpen: 2, PingTimeout: time.Second}
	c := &connector{}
	for _, change := range []func(*sqlpool.Config){
		func(x *sqlpool.Config) { x.MaxOpen = 0 },
		func(x *sqlpool.Config) { x.MaxIdle = -1 },
		func(x *sqlpool.Config) { x.MaxIdle = 3 },
		func(x *sqlpool.Config) { x.MaxLifetime = -1 },
		func(x *sqlpool.Config) { x.MaxIdleTime = -1 },
		func(x *sqlpool.Config) { x.PingTimeout = 0 },
	} {
		bad := cfg
		change(&bad)
		if db, err := sqlpool.Open(t.Context(), c, bad); err == nil || db != nil {
			t.Fatal(bad)
		}
	}
	for _, bad := range []driver.Connector{nil, (*connector)(nil)} {
		if db, err := sqlpool.Open(t.Context(), bad, cfg); err == nil || db != nil {
			t.Fatal("nil connector")
		}
	}
	type wrapper struct{ context.Context }
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if db, err := sqlpool.Open(ctx, c, cfg); db != nil || !errors.Is(err, context.Canceled) || errors.Is(err, sqlpool.ErrProbe) {
		t.Fatal("canceled before acquisition", db, err)
	}
	for _, bad := range []context.Context{nil, (*wrapper)(nil)} {
		if db, err := sqlpool.Open(bad, c, cfg); err == nil || db != nil {
			t.Fatal("invalid context")
		}
	}
	if c.connects.Load() != 0 || c.closed.Load() != 0 {
		t.Fatal("acquired connector too early")
	}
}

func TestProbeAndCloseFailures(t *testing.T) {
	probe, cleanup := errors.New("probe"), errors.New("cleanup")
	for _, c := range []*connector{
		{connectErr: probe, closeErr: cleanup},
		{ping: func(context.Context) error { return probe }, closeErr: cleanup},
	} {
		db, err := sqlpool.Open(t.Context(), c, sqlpool.Config{MaxOpen: 1, MaxIdle: 1, PingTimeout: time.Second})
		if db != nil || !errors.Is(err, sqlpool.ErrProbe) || !errors.Is(err, probe) || !errors.Is(err, cleanup) || c.closed.Load() != 1 {
			t.Fatal(db, err, c.closed.Load())
		}
		if c.connectErr == nil && c.closedConns.Load() != 1 {
			t.Fatal("connection leak")
		}
	}
}

func TestTimeoutAndLateSuccess(t *testing.T) {
	c := &connector{ping: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}
	cfg := sqlpool.Config{MaxOpen: 1, MaxIdle: 1, PingTimeout: 25 * time.Millisecond}
	if db, err := sqlpool.Open(t.Context(), c, cfg); db != nil || !errors.Is(err, sqlpool.ErrProbe) || !errors.Is(err, context.DeadlineExceeded) || c.closed.Load() != 1 {
		t.Fatal(db, err)
	}
	parent, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	cfg.PingTimeout = time.Minute
	c = &connector{ping: func(ctx context.Context) error {
		d, _ := ctx.Deadline()
		want, _ := parent.Deadline()
		if d != want {
			t.Fatalf("deadline %v, want %v", d, want)
		}
		cancel()
		return nil
	}}
	if db, err := sqlpool.Open(parent, c, cfg); db != nil || !errors.Is(err, sqlpool.ErrProbe) || !errors.Is(err, context.Canceled) || c.closedConns.Load() != 1 || c.closed.Load() != 1 {
		t.Fatal(db, err)
	}
}

func TestLimitsAndClose(t *testing.T) {
	c := &connector{}
	cfg := sqlpool.Config{MaxOpen: 1, MaxIdle: 0, MaxLifetime: time.Hour, MaxIdleTime: time.Minute, PingTimeout: time.Second}
	db, err := sqlpool.Open(t.Context(), c, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	if stats := db.Stats(); stats.MaxOpenConnections != 1 || stats.Idle != 0 || c.closedConns.Load() != 1 {
		t.Fatal(stats)
	}
	held, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if err = db.PingContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if err = held.Close(); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if c.closed.Load() != 1 || c.closedConns.Load() != 2 {
		t.Fatal("unexpected close count")
	}
}
