package etcdclient

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v2/registry"
	clientv3 "go.etcd.io/etcd/client/v3"
	"go.uber.org/zap"
)

func TestConfig(t *testing.T) {
	for _, addr := range []string{"", "localhost", "https://host:1234", "127.0.0.1:0", "test:SYNTHETIC@host:1234", "http://host:1234/path"} {
		c := Config{Endpoints: []string{addr}, Timeout: time.Second}
		if err := c.validate(); !errors.Is(err, ErrConfig) {
			t.Fatal("invalid endpoint")
		}
	}
	c := Config{Endpoints: []string{"https://host:1234"}, Timeout: time.Second, TLS: &tls.Config{}, Username: "test", Password: "SYNTHETIC"}
	data, _ := json.Marshal(c)
	if strings.Contains(fmt.Sprintf("%v%#v%s", c, c, data), "SYNTHETIC") || c.validate() != nil {
		t.Fatal("credentials")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Open(ctx, c); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := l.Close(); err != nil {
			t.Error(err)
		}
	}()
	client, err := Open(t.Context(), Config{Endpoints: []string{l.Addr().String()}, Timeout: 50 * time.Millisecond})
	if client != nil || !errors.Is(err, ErrProbe) {
		t.Fatal(err)
	}
}

func TestCancel(t *testing.T) {
	client, err := clientv3.New(clientv3.Config{Endpoints: []string{"127.0.0.1:0"}, Logger: zap.NewNop()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	}()
	for _, prefix := range []string{"", "/", "foo", "/foo/../etc", "//"} {
		if _, err := NewRegistrar(client, prefix, 3*time.Second); !errors.Is(err, ErrConfig) {
			t.Fatal("prefix")
		}
	}
	r, err := NewRegistrar(client, "/test", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Register(t.Context(), nil); !errors.Is(err, ErrConfig) {
		t.Fatal(err)
	}
	if _, err = r.GetService(t.Context(), "../bad"); !errors.Is(err, ErrConfig) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	i := &registry.ServiceInstance{ID: "one", Name: "sample", Endpoints: []string{"http://127.0.0.1:1"}}
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			if err := r.Register(ctx, i); !errors.Is(err, context.Canceled) && !errors.Is(err, ErrConflict) {
				t.Error(err)
			}
			if err := r.Deregister(ctx, i); !errors.Is(err, ErrOwner) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestIntegration(t *testing.T) {
	addr := os.Getenv("GOBASE_ETCD_ADDR")
	if addr == "" {
		t.Skip("set GOBASE_ETCD_ADDR for a disposable instance")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	start, detach := context.WithCancel(ctx)
	client, err := Open(start, Config{Endpoints: []string{addr}, Timeout: 4 * time.Second})
	detach()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	}()
	prefix := "/gobase-test-" + rand.Text()
	defer func() {
		if _, err = client.Delete(ctx, prefix+"/", clientv3.WithPrefix()); err != nil {
			t.Error("cleanup")
		}
	}()
	newReg := func() *Registrar {
		r, e := NewRegistrar(client, prefix, 3*time.Second)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	a, b := newReg(), newReg()
	i := &registry.ServiceInstance{ID: "one", Name: "items", Endpoints: []string{"http://127.0.0.1:12345"}}
	watch, err := a.Watch(ctx, i.Name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := watch.Stop(); err != nil {
			t.Error(err)
		}
	}()
	next := make(chan error, 1)
	go func() {
		list, e := watch.Next()
		if e == nil && len(list) != 1 {
			e = errors.New("missing first registration")
		}
		next <- e
	}()
	if err = a.Register(ctx, i); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Deregister(ctx, i) }()
	if e := <-next; e != nil {
		t.Fatal(e)
	}
	if err = b.Register(ctx, i); !errors.Is(err, ErrConflict) {
		t.Fatal("duplicate was not rejected")
	}
	if err = b.Deregister(ctx, i); !errors.Is(err, ErrOwner) {
		t.Fatal("unowned removal")
	}
	select {
	case <-a.Done():
		t.Fatal("lease lost early")
	case <-time.After(3500 * time.Millisecond):
	}
	instances, err := a.GetService(ctx, i.Name)
	if err != nil || len(instances) != 1 || instances[0].ID != i.ID {
		t.Fatal("not renewed", err)
	}
	// Move the key to another lease before stale A attempts cleanup.
	key := prefix + "/" + i.Name + "/" + i.ID
	if _, err = client.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	c := newReg()
	i.Version = "next"
	if err = c.Register(ctx, i); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Deregister(ctx, i) }()
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if e := a.Deregister(ctx, i); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	instances, err = c.GetService(ctx, i.Name)
	if err != nil || len(instances) != 1 || instances[0].Version != "next" {
		t.Fatal("stale deregistration deleted a replacement")
	}
	if err = c.Deregister(ctx, i); err != nil {
		t.Fatal(err)
	}
	if list, err := watch.Next(); err != nil || len(list) != 0 {
		t.Fatal("missed removal", err)
	}
	go func() { _, err := watch.Next(); next <- err }()
	if err := watch.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := <-next; !errors.Is(err, context.Canceled) {
		t.Fatal("watch stop", err)
	}
	if instances, err = c.GetService(ctx, i.Name); err != nil || len(instances) != 0 {
		t.Fatal("record not removed")
	}
	lost := newReg()
	if err = lost.Register(ctx, i); err != nil {
		t.Fatal(err)
	}
	if _, err = client.Revoke(ctx, lost.lease); err != nil {
		t.Fatal(err)
	}
	select {
	case <-lost.Done():
		if !errors.Is(lost.Err(), ErrLost) {
			t.Fatal(lost.Err())
		}
	case <-ctx.Done():
		t.Fatal("lost lease not signaled")
	}
}

func ExampleOpen() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Open(ctx, Config{Endpoints: []string{"127.0.0.1:2379"}, Timeout: time.Second})
	fmt.Println(errors.Is(err, context.Canceled))
	// Output: true
}

type blockedLease struct {
	clientv3.Lease
	entered, release chan struct{}
}

func (l *blockedLease) Revoke(ctx context.Context, _ clientv3.LeaseID) (*clientv3.LeaseRevokeResponse, error) {
	close(l.entered)
	select {
	case <-l.release:
		return &clientv3.LeaseRevokeResponse{}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestDeregisterWaiterDeadline(t *testing.T) {
	l := &blockedLease{entered: make(chan struct{}), release: make(chan struct{})}
	r, err := NewRegistrar(&clientv3.Client{Lease: l}, "/test", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	i := &registry.ServiceInstance{ID: "own", Name: "test"}
	r.used, r.id, r.name, r.stop = true, i.ID, i.Name, func() { close(r.done) }
	close(r.completed)
	first := make(chan error, 1)
	go func() { first <- r.Deregister(t.Context(), i) }()
	select {
	case <-l.entered:
	case <-time.After(time.Second):
		close(l.release)
		t.Fatal("revoke did not begin")
	}
	short, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	second := make(chan error, 1)
	go func() { second <- r.Deregister(short, i) }()
	select {
	case err := <-second:
		if !errors.Is(err, context.DeadlineExceeded) {
			close(l.release)
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		close(l.release)
		t.Fatal("waiter blocked until network completed")
	}
	close(l.release)
	if err = <-first; err != nil {
		t.Fatal(err)
	}
	if err = r.Deregister(t.Context(), i); err != nil {
		t.Fatal("waiter overwrote shared result")
	}
}
