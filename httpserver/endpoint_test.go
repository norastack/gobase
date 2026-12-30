package httpserver_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/norastack/gobase/app"
	"github.com/norastack/gobase/httpserver"
)

var _ app.Lifecycle = (*httpserver.Endpoint)(nil)

func config() *http.Server {
	return &http.Server{Addr: "127.0.0.1:0", Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Second, ErrorLog: log.New(io.Discard, "", 0)}
}

func endpoint(t *testing.T, s *http.Server) *httpserver.Endpoint {
	t.Helper()
	e, err := httpserver.New(s, "tcp4")
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func await(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout")
	}
}

func TestConfig(t *testing.T) {
	for _, edit := range []func(*http.Server){
		func(s *http.Server) { s.Addr = "" }, func(s *http.Server) { s.Addr = "127.0.0.1:99999" },
		func(s *http.Server) { s.Handler = http.HandlerFunc(nil) }, func(s *http.Server) { s.Handler = nil },
		func(s *http.Server) { s.ReadHeaderTimeout = 0 }, func(s *http.Server) { s.IdleTimeout = -1 },
	} {
		s := config()
		edit(s)
		if _, err := httpserver.New(s, "tcp"); !errors.Is(err, httpserver.ErrConfig) {
			t.Fatal(err)
		}
	}
	if _, err := httpserver.New(config(), "udp"); !errors.Is(err, httpserver.ErrConfig) {
		t.Fatal(err)
	}
	e := endpoint(t, config())
	if err := e.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	await(t, e.Done())
	if !errors.Is(e.Start(t.Context()), httpserver.ErrStarted) {
		t.Fatal("restart")
	}
	e = endpoint(t, config())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(e.Start(ctx), context.Canceled) || e.Addr() != "" || !errors.Is(e.Err(), context.Canceled) {
		t.Fatal("startup cancellation")
	}
	await(t, e.Done())
}

func TestUnexpectedServeExit(t *testing.T) {
	s := config()
	// Simulate a pre-closed server to force Serve to return before Stop.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	e := endpoint(t, s)
	if err := e.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	await(t, e.Done())
	if !errors.Is(e.Err(), http.ErrServerClosed) || !errors.Is(e.Stop(t.Context()), http.ErrServerClosed) {
		t.Fatal("lost serve failure")
	}
}

func TestConcurrentStop(t *testing.T) {
	e := endpoint(t, config())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	cancel()
	s := config()
	s.Addr = e.Addr()
	other := endpoint(t, s)
	var bind *net.OpError
	if !errors.As(other.Start(t.Context()), &bind) {
		t.Fatal("late bind failure")
	}
	await(t, other.Done())
	c := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := c.Get("http://" + e.Addr())
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			if err := e.Stop(t.Context()); err != nil || e.Err() != nil {
				t.Errorf("unexpected stop: %v", err)
			}
		})
	}
	wg.Wait()
	await(t, e.Done())
	rebind(t, e.Addr())
}

func rebind(t *testing.T, addr string) {
	t.Helper()
	l, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDrainAndForceClose(t *testing.T) {
	for _, force := range []bool{false, true} {
		s := config()
		entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
		s.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(entered)
			defer close(finished)
			if force {
				<-r.Context().Done()
				return
			}
			<-release
			w.WriteHeader(204)
		})
		e := endpoint(t, s)
		if err := e.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		request := make(chan error, 1)
		go func() {
			c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
			r, err := c.Get("http://" + e.Addr())
			if err == nil {
				err = r.Body.Close()
				if r.StatusCode != 204 {
					err = errors.New("bad status")
				}
			}
			request <- err
		}()
		await(t, entered)
		budget := time.Second
		if force {
			budget = 25 * time.Millisecond
		}
		ctx, cancel := context.WithTimeout(t.Context(), budget)
		stopped := make(chan error, 1)
		go func() { stopped <- e.Stop(ctx) }()
		await(t, e.Done())
		if !force {
			select {
			case err := <-stopped:
				t.Fatal("Stop returned before handler drained", err)
			default:
			}
			canceled, abort := context.WithCancel(t.Context())
			abort()
			if !errors.Is(e.Stop(canceled), context.Canceled) {
				t.Fatal("waiting caller ignored cancellation")
			}
			close(release)
		}
		err := <-stopped
		cancel()
		await(t, finished)
		reqErr := <-request
		if force {
			if !errors.Is(err, context.DeadlineExceeded) || reqErr == nil || !errors.Is(e.Stop(t.Context()), context.DeadlineExceeded) {
				t.Fatal(err, reqErr)
			}
		} else if err != nil || reqErr != nil {
			t.Fatal(err, reqErr)
		}
		rebind(t, e.Addr())
	}
}

func TestStartStopRace(t *testing.T) {
	for range 16 {
		e := endpoint(t, config())
		start := make(chan error, 1)
		go func() { start <- e.Start(t.Context()) }()
		if err := e.Stop(t.Context()); err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if err := <-start; err != nil && !errors.Is(err, httpserver.ErrStarted) && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		await(t, e.Done())
	}
}

func ExampleEndpoint() {
	e, err := httpserver.New(&http.Server{Addr: "127.0.0.1:0", Handler: http.NewServeMux(), ReadHeaderTimeout: 5 * time.Second}, "tcp4")
	if err != nil {
		panic(err)
	}
	if err = e.Start(context.Background()); err != nil {
		panic(err)
	}
	fmt.Println(e.Addr() != "")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	fmt.Println(e.Stop(ctx))
	// Output:
	// true
	// <nil>
}

func TestStopWhileBaseContextBlocked(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	s := config()
	s.BaseContext = func(net.Listener) context.Context {
		close(entered)
		<-release
		return context.Background()
	}
	e := endpoint(t, s)
	if err := e.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	await(t, entered)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- e.Stop(ctx) }()
	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) {
			close(release)
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		close(release)
		t.Fatal("Stop waited for blocked BaseContext")
	}
	select {
	case <-e.Stopped():
		t.Fatal("reported stopped while BaseContext still blocked")
	default:
	}
	close(release)
	await(t, e.Stopped())
	if err := e.Stop(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("first deadline lost", err)
	}
	rebind(t, e.Addr())
}
