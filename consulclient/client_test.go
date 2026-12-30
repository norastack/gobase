package consulclient

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v2/registry"
	"github.com/hashicorp/consul/api"
)

func clearEnv(t *testing.T) {
	t.Setenv(api.HTTPTokenEnvName, "")
	t.Setenv(api.HTTPTokenFileEnvName, "")
	t.Setenv(api.HTTPNamespaceEnvName, "")
	t.Setenv(api.HTTPPartitionEnvName, "")
}
func fixture(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	clearEnv(t)
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	client, err := Open(t.Context(), Config{Address: s.Listener.Addr().String(), Scheme: "http", Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestProbe(t *testing.T) {
	clearEnv(t)
	c := Config{Address: "127.0.0.1:8500", Scheme: "http", Timeout: time.Second, Token: "SYNTHETIC"}
	data, _ := json.Marshal(c)
	if strings.Contains(fmt.Sprintf("%v%#v%s", c, c, data), "SYNTHETIC") || c.valid() {
		t.Fatal("credential exposure")
	}
	c.Token = ""
	t.Setenv(api.HTTPTokenEnvName, "other")
	if c.valid() {
		t.Fatal("implicit token")
	}
	t.Setenv(api.HTTPTokenEnvName, "")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "SYNTHETIC", http.StatusInternalServerError)
	}))
	defer s.Close()
	c.Address = s.Listener.Addr().String()
	if _, err := Open(t.Context(), c); !errors.Is(err, ErrProbe) || strings.Contains(err.Error(), "SYNTHETIC") {
		t.Fatal("probe")
	}
}

func TestRegisterRollback(t *testing.T) {
	var mu sync.Mutex
	var attempted, removed string
	client := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/v1/status/leader":
			_, _ = fmt.Fprint(w, `"127.0.0.1:8300"`)
		case r.URL.Path == "/v1/agent/service/register":
			var reg api.AgentServiceRegistration
			if json.NewDecoder(r.Body).Decode(&reg) != nil {
				t.Error("body")
			}
			attempted = reg.ID
			http.Error(w, "SYNTHETIC", http.StatusInternalServerError)
		case strings.HasPrefix(r.URL.Path, "/v1/agent/service/deregister/"):
			removed = strings.TrimPrefix(r.URL.Path, "/v1/agent/service/deregister/")
		default:
			t.Error("unexpected request")
		}
	})
	r, err := NewRegistrar(client.Client, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	i := &registry.ServiceInstance{Name: "test", ID: "other-owner", Endpoints: []string{"grpc://127.0.0.1:12345"}}
	if err = r.Register(t.Context(), i); !errors.Is(err, ErrRegistration) || strings.Contains(err.Error(), "SYNTHETIC") {
		t.Fatal("wrong failure")
	}
	if !errors.Is(r.Deregister(t.Context(), i), ErrOwner) {
		t.Fatal("unowned deregistration")
	}
	mu.Lock()
	if attempted == "" || attempted == i.ID || removed != attempted {
		t.Fatal("unrelated record at risk")
	}
	mu.Unlock()
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if e := client.Close(); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	if _, err := client.Status().Leader(); !errors.Is(err, ErrClosed) {
		t.Fatal("request after close")
	}
}

func TestLost(t *testing.T) {
	var mu sync.Mutex
	count := 0
	client := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/status/leader" {
			_, _ = fmt.Fprint(w, `"127.0.0.1:8300"`)
			return
		}
		if strings.Contains(r.URL.Path, "/check/update/") {
			mu.Lock()
			defer mu.Unlock()
			count++
			if count > 1 {
				http.Error(w, "denied", http.StatusForbidden)
			}
		}
	})
	r, err := NewRegistrar(client.Client, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	i := &registry.ServiceInstance{Name: "test", ID: "a", Endpoints: []string{"http://127.0.0.1:12345"}}
	if err = r.Register(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.Done():
		if !errors.Is(r.Err(), ErrLost) {
			t.Fatal("loss")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("timeout")
	}
	if err = r.Deregister(t.Context(), i); err != nil {
		t.Fatal(err)
	}
}

func TestIntegration(t *testing.T) {
	addr := os.Getenv("GOBASE_CONSUL_ADDR")
	if addr == "" {
		t.Skip("set GOBASE_CONSUL_ADDR for a disposable instance")
	}
	clearEnv(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	client, err := Open(ctx, Config{Address: addr, Scheme: "http", Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	}()
	newReg := func() *Registrar {
		r, e := NewRegistrar(client.Client, 3*time.Second)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	a, b := newReg(), newReg()
	i := &registry.ServiceInstance{Name: "gobase-" + strings.ToLower(rand.Text()), ID: "same-public-id", Endpoints: []string{"http://127.0.0.1:12345"}}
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
	select {
	case <-a.Done():
		t.Fatal("heartbeat lost")
	case <-time.After(3500 * time.Millisecond):
	}
	all, err := a.GetService(ctx, i.Name)
	if err != nil || len(all) != 1 || all[0].ID != i.ID {
		t.Fatal("not renewed", err)
	}
	i.Version = "next"
	if err = b.Register(ctx, i); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Deregister(ctx, i) }()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := a.Deregister(ctx, i); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	all, err = b.GetService(ctx, i.Name)
	if err != nil || len(all) != 1 || all[0].Version != "next" {
		t.Fatal("stale delete", err, len(all))
	}
	if err = b.Deregister(ctx, i); err != nil {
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
	if all, err = b.GetService(ctx, i.Name); err != nil || len(all) != 0 {
		t.Fatal("not removed", err)
	}
}

func ExampleOpen() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Open(ctx, Config{Address: "127.0.0.1:8500", Scheme: "https", Timeout: time.Second, Token: "example"})
	fmt.Println(errors.Is(err, context.Canceled))
	// Output: true
}

func TestDeregisterWaiterDeadline(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	client := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/status/leader":
			_, _ = fmt.Fprint(w, `"127.0.0.1:8300"`)
		case strings.HasPrefix(r.URL.Path, "/v1/agent/service/deregister/"):
			close(entered)
			<-release
		}
	})
	r, err := NewRegistrar(client.Client, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	i := &registry.ServiceInstance{ID: "own", Name: "test", Endpoints: []string{"http://127.0.0.1:1"}}
	if err = r.Register(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	first := make(chan error, 1)
	go func() { first <- r.Deregister(t.Context(), i) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("deregister did not begin")
	}
	short, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	second := make(chan error, 1)
	go func() { second <- r.Deregister(short, i) }()
	select {
	case err := <-second:
		if !errors.Is(err, context.DeadlineExceeded) {
			close(release)
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		close(release)
		t.Fatal("waiter blocked until network completed")
	}
	close(release)
	if err = <-first; err != nil {
		t.Fatal(err)
	}
	if err = r.Deregister(t.Context(), i); err != nil {
		t.Fatal("waiter overwrote shared result")
	}
}
