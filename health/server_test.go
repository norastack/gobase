package health_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/norastack/gobase/health"
)

func newServer(t *testing.T, c health.Config) *health.Server {
	t.Helper()
	s, err := health.New(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return s
}
func get(s *health.Server, path string) int {
	rr := httptest.NewRecorder()
	s.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
	return rr.Code
}

func TestHTTPAndDrain(t *testing.T) {
	var unavailable atomic.Bool
	s := newServer(t, health.Config{Ready: []health.Check{
		func(context.Context) error {
			if unavailable.Load() {
				return errors.New("PRIVATE")
			}
			return nil
		},
	}})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(ctx); err == nil {
		t.Fatal("double start")
	}
	client := &http.Client{Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	check := func(method, path string, status int) {
		t.Helper()
		req, err := http.NewRequest(method, "http://"+s.Addr()+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if err != nil || res.StatusCode != status || strings.Contains(string(data), "PRIVATE") || method == "HEAD" && len(data) > 0 {
			t.Fatal(res.Status, err, string(data))
		}
	}
	check("GET", "/healthz", 200)
	check("GET", "/readyz", 503)
	check("GET", "/debug/pprof/", 404)
	check("POST", "/livez", 405)
	s.SetReady(true)
	check("HEAD", "/readyz", 200)
	unavailable.Store(true)
	check("GET", "/readyz", 503)
	check("GET", "/livez", 200)
	unavailable.Store(false)
	check("GET", "/readyz", 200)
	cancel()
	deadline := time.Now().Add(time.Second)
	for get(s, "/readyz") == 200 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	s.SetReady(true)
	check("GET", "/readyz", 503)
	check("GET", "/livez", 200)
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	default:
		t.Fatal("server not stopped")
	}
	if s.Err() != nil || get(s, "/livez") != 503 {
		t.Fatal(s.Err())
	}
	ln, err := net.Listen("tcp", s.Addr())
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
}

func TestCheckIsolationAndPanic(t *testing.T) {
	s := newServer(t, health.Config{Live: []health.Check{func(context.Context) error { panic("PRIVATE") }}})
	if get(s, "/livez") != 503 || get(s, "/healthz") != 503 {
		t.Fatal("panic ignored")
	}
	if err := s.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(t.Context()); err == nil {
		t.Fatal("restarted stopped server")
	}
}

func TestConcurrentProbes(t *testing.T) {
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	s := newServer(t, health.Config{Timeout: 3 * time.Second, CacheTTL: time.Minute, Ready: []health.Check{
		func(context.Context) error {
			if calls.Add(1) == 1 {
				close(entered)
			}
			<-release
			return nil
		},
	}})
	s.SetReady(true)
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			if got := get(s, "/readyz"); got != 200 {
				t.Errorf("status %d", got)
			}
		})
	}
	<-entered
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, "GET", "/readyz", nil))
	if rec.Code != 503 {
		t.Error("request cancellation ignored")
	}
	close(release)
	wg.Wait()
	if get(s, "/readyz") != 200 || calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
	s.SetReady(false)
	if get(s, "/readyz") != 503 {
		t.Fatal("cache hid unready state")
	}
	s.SetReady(true)
	s.Drain()
	if get(s, "/readyz") != 503 {
		t.Fatal("cache hid drain")
	}
}

func TestTimeoutBoundsUncooperativeProbe(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	defer close(release)
	s := newServer(t, health.Config{Timeout: 20 * time.Millisecond, Live: []health.Check{
		func(context.Context) error { calls.Add(1); <-release; return nil },
	}})
	done := make(chan bool, 1)
	go func() {
		for range 10 {
			if get(s, "/livez") != 503 {
				done <- false
				return
			}
		}
		done <- true
	}()
	select {
	case ok := <-done:
		if !ok || calls.Load() != 1 {
			t.Fatal(calls.Load())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("probe did not time out")
	}
}

func TestStopUnblocksChecks(t *testing.T) {
	started, returned := make(chan struct{}), make(chan struct{})
	s := newServer(t, health.Config{Live: []health.Check{
		func(ctx context.Context) error { close(started); <-ctx.Done(); close(returned); return ctx.Err() },
	}})
	status := make(chan int, 1)
	go func() { status <- get(s, "/livez") }()
	<-started
	if err := s.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("probe did not cancel")
	}
	if <-status != 503 {
		t.Fatal("unexpected success")
	}
}

func TestValidationAndBindFailures(t *testing.T) {
	for _, cfg := range []health.Config{{Timeout: -1}, {CacheTTL: -1}, {Live: []health.Check{nil}}, {Ready: []health.Check{nil}}} {
		if _, err := health.New(cfg); err == nil {
			t.Fatal("accepted invalid configuration")
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := ln.Close(); err != nil {
			t.Error(err)
		}
	}()
	s := newServer(t, health.Config{Address: ln.Addr().String()})
	if err := s.Start(t.Context()); err == nil {
		t.Fatal("expected bind error")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Start(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestTTLAndMidRequestDrain(t *testing.T) {
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	s := newServer(t, health.Config{CacheTTL: 10 * time.Millisecond, Ready: []health.Check{func(context.Context) error {
		if calls.Add(1) == 2 {
			close(entered)
			<-release
		}
		return nil
	}}})
	s.SetReady(true)
	if get(s, "/readyz") != 200 {
		t.Fatal("initial request failed")
	}
	time.Sleep(20 * time.Millisecond)
	result := make(chan int, 1)
	go func() { result <- get(s, "/readyz") }()
	<-entered
	s.Drain()
	close(release)
	if <-result != 503 {
		t.Fatal("accepted a request during drain")
	}
}
