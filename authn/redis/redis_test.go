package redis

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	driver "github.com/redis/go-redis/v9"

	"github.com/norastack/gobase/authn"
)

func ExampleNew() {
	client := driver.NewClient(&driver.Options{Addr: "localhost:6379", ContextTimeoutEnabled: true})
	defer func() {
		if err := client.Close(); err != nil {
			panic(err)
		}
	}()
	store, err := New(client, "example")
	fmt.Println(store != nil, err)
	// Output: true <nil>
}

type failing struct{}

func (failing) Get(context.Context, string) *driver.StringCmd {
	return driver.NewStringResult("", errors.New("backend detail"))
}
func (failing) Eval(context.Context, string, []string, ...any) *driver.Cmd {
	return driver.NewCmdResult(nil, errors.New("backend detail"))
}

func TestStore(t *testing.T) {
	var client *driver.Client
	if _, err := New(client, "test"); err == nil {
		t.Fatal("typed nil")
	}
	if _, err := New(failing{}, "bad:prefix"); err == nil {
		t.Fatal("bad prefix")
	}
	s, err := New(failing{}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if s.key("a:b", "c", "d") == s.key("a", "b:c", "d") {
		t.Fatal("ambiguous key")
	}
	if _, err := s.Revoked(t.Context(), "a", "b", "c"); err != authn.ErrUnavailable {
		t.Fatal(err)
	}
	if err := s.Revoke(t.Context(), "a", "b", "c", time.Now().Add(time.Minute)); err != authn.ErrUnavailable {
		t.Fatal(err)
	}
	if err := s.Revoke(t.Context(), "a", "b", "c", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.Revoke(t.Context(), "a", "b", "c", time.Time{}); err != authn.ErrInvalid {
		t.Fatal(err)
	}
	if _, err := s.Revoked(t.Context(), "a", "", "c"); err != authn.ErrInvalid {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Revoked(ctx, "a", "b", "c"); err != context.Canceled {
		t.Fatal(err)
	}
	if err := s.Revoke(ctx, "a", "b", "c", time.Now()); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestRedis(t *testing.T) {
	addr := os.Getenv("GOBASE_REDIS_ADDR")
	if addr == "" {
		t.Skip("set GOBASE_REDIS_ADDR for isolated Redis integration")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := driver.NewClient(&driver.Options{Addr: addr, ContextTimeoutEnabled: true})
	defer func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	}()
	s, err := New(client, "test_"+uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	key := s.key("issuer", "access", "item")
	defer client.Del(ctx, key)
	if hit, err := s.Revoked(ctx, "issuer", "access", "item"); hit || err != nil {
		t.Fatal(hit, err)
	}
	start := time.Now().Truncate(time.Millisecond).Add(time.Minute + 1)
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() {
			if err := s.Revoke(ctx, "issuer", "access", "item", start.Add(time.Duration(i)*time.Second)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if hit, err := s.Revoked(ctx, "issuer", "access", "item"); !hit || err != nil {
		t.Fatal(hit, err)
	}
	if hit, err := s.Revoked(ctx, "issuer", "refresh", "item"); hit || err != nil {
		t.Fatal(hit, err)
	}
	if until, err := client.Get(ctx, key).Int64(); err != nil || until != start.Add(23*time.Second).UnixMilli()+1 {
		t.Fatal("incorrect deadline")
	}
	if ttl, err := client.PTTL(ctx, key).Result(); err != nil || ttl < time.Minute || ttl > 84*time.Second {
		t.Fatal("incorrect TTL")
	}
}

// hiddenQueue models a wrapper exposing only the narrow store interface.
type hiddenQueue struct{ Client }

func TestQueued(t *testing.T) {
	client := driver.NewClient(&driver.Options{Addr: "127.0.0.1:0"})
	defer func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	}()
	for _, pipe := range []driver.Pipeliner{client.Pipeline(), client.TxPipeline()} {
		if _, err := New(pipe, "test"); err == nil || pipe.Len() != 0 {
			t.Fatal("accepted pipeline")
		}
		s, err := New(hiddenQueue{pipe}, "test")
		if err != nil {
			t.Fatal(err)
		}
		if hit, err := s.Revoked(t.Context(), "a", "b", "c"); hit || err != authn.ErrUnavailable {
			t.Fatal(hit, err)
		}
		if err := s.Revoke(t.Context(), "a", "b", "c", time.Now().Add(time.Minute)); err != authn.ErrUnavailable {
			t.Fatal(err)
		}
		if pipe.Len() != 2 {
			t.Fatal("expected both commands to remain queued")
		}
		pipe.Discard()
	}
}

type acknowledged struct {
	failing
	cancel context.CancelFunc
}

func (a acknowledged) Eval(context.Context, string, []string, ...any) *driver.Cmd {
	a.cancel()
	return driver.NewCmdResult(int64(1), nil)
}
func TestAcknowledgedBeforeCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, err := New(acknowledged{cancel: cancel}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Revoke(ctx, "iss", "access", "id", time.Now().Add(time.Hour)); err != nil || ctx.Err() != context.Canceled {
		t.Fatal(err, ctx.Err())
	}
}
