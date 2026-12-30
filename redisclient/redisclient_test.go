package redisclient_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/norastack/gobase/redisclient"
	"github.com/redis/go-redis/v9"
)

func ExampleOpen() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	opts := &redis.Options{Addr: "127.0.0.1:6379", MaxRetries: -1}
	client, err := redisclient.Open(ctx, opts, time.Second)
	fmt.Println(client == nil, errors.Is(err, context.Canceled))
	// Output: true true
}

func TestInvalid(t *testing.T) {
	for _, opts := range []*redis.Options{nil, {}, {Addr: "local", ReadTimeout: -2}, {Addr: "local", MinIdleConns: 3, MaxActiveConns: 1}} {
		if c, err := redisclient.Open(t.Context(), opts, time.Second); c != nil || !errors.Is(err, redisclient.ErrConfig) {
			t.Fatal("accepted invalid options")
		}
	}
}

func TestProbeClosesSocket(t *testing.T) {
	closed := make(chan struct{})
	opts := &redis.Options{Addr: "synthetic.invalid:6379", MaxRetries: -1, DialerRetries: 1,
		Dialer: func(context.Context, string, string) (net.Conn, error) {
			a, b := net.Pipe()
			go func() {
				_, _ = io.Copy(io.Discard, b)
				if err := b.Close(); err != nil {
					t.Error(err)
				}
				close(closed)
			}()
			return a, nil
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if c, err := redisclient.Open(ctx, opts, 5*time.Second); c != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(c != nil, err)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("socket not closed")
	}
	if opts.ContextTimeoutEnabled || opts.MaxRetries != -1 {
		t.Fatal("caller options modified")
	}
}

func TestFailedDial(t *testing.T) {
	if os.Getenv("GOBASE_DIAL_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestFailedDial$")
		cmd.Env = append(os.Environ(), "GOBASE_DIAL_CHILD=1")
		out, err := cmd.CombinedOutput()
		if err != nil || strings.Contains(string(out), "CANARY") {
			t.Fatal("failed dial or SDK disclosed raw error")
		}
		return
	}
	cause := errors.New("CANARY")
	opts := &redis.Options{Addr: "synthetic.invalid:6379", MaxRetries: -1, DialerRetries: 1, Dialer: func(context.Context, string, string) (net.Conn, error) { return nil, cause }}
	if c, err := redisclient.Open(t.Context(), opts, time.Second); c != nil || !errors.Is(err, cause) || strings.Contains(err.Error(), "CANARY") {
		t.Fatal("bad diagnostic")
	}
}

func TestRedis(t *testing.T) {
	addr := os.Getenv("GOBASE_REDIS_ADDR")
	if addr == "" {
		t.Skip("requires isolated Redis")
	}
	opts := &redis.Options{Addr: addr, MaxRetries: -1, PoolSize: 1, MaxActiveConns: 1}
	c, err := redisclient.Open(t.Context(), opts, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}()
	if !c.Options().ContextTimeoutEnabled || c.Options().MaxRetries != 0 || opts.MaxRetries != -1 {
		t.Fatal("unexpected client options")
	}
	conn := c.Conn()
	if err := conn.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := c.Ping(ctx).Err(); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("pool exhaustion", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if err := c.Ping(t.Context()).Err(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestDefaultProbeBudget(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := ln.Close(); err != nil {
			t.Error(err)
		}
	}()
	done := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		_, err = io.Copy(io.Discard, c)
		done <- errors.Join(err, c.Close())
	}()
	start := time.Now()
	c, err := redisclient.Open(t.Context(), &redis.Options{Addr: ln.Addr().String()}, 150*time.Millisecond)
	if c != nil || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatal("startup overran its deadline", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("default socket still open")
	}
}
