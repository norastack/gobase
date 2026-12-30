package health

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Config describes one health handler. Zero CacheTTL disables completed-result
// caching. Concurrent requests for the same probe still share a check batch.
type Config struct {
	Address  string        // Start defaults to a loopback address with an ephemeral port.
	Timeout  time.Duration // Per probe batch, defaults to one second.
	CacheTTL time.Duration
	Live     []Check // Local process health only.
	Ready    []Check // Dependencies required to accept work.
}

const (
	starting int32 = iota
	ready
	draining
	stopped
)

// Server is single-use and starts unready. Call SetReady(true) when the
// application can accept work. Calling Drain is irreversible.
type Server struct {
	address          string
	live, readyProbe probe
	state            atomic.Int32
	owner            context.Context
	cancel           context.CancelFunc
	mu               sync.Mutex
	server           *http.Server
	stopDrain        func() bool
	done             chan struct{}
	serveErr         error
	stopOnce         sync.Once
	stopErr          error
}

// Validate checks timing and check definitions without binding a port.
func (c Config) Validate() error {
	if c.Timeout < 0 || c.CacheTTL < 0 {
		return errors.New("health: negative timeout or cache duration")
	}
	if c.Timeout > (1<<63-1)-5*time.Second {
		return errors.New("health: timeout too large")
	}
	if err := validateChecks(c.Live); err != nil {
		return err
	}
	return validateChecks(c.Ready)
}

// New validates the configuration without opening a listener.
func New(c Config) (*Server, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if c.Timeout == 0 {
		c.Timeout = time.Second
	}
	if c.Address == "" {
		c.Address = "127.0.0.1:0"
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Server{
		address: c.Address, owner: ctx, cancel: cancel, done: make(chan struct{}),
		live:       probe{checks: slices.Clone(c.Live), timeout: c.Timeout, ttl: c.CacheTTL},
		readyProbe: probe{checks: slices.Clone(c.Ready), timeout: c.Timeout, ttl: c.CacheTTL},
	}, nil
}

// SetReady controls admission independently of cached dependency checks.
func (s *Server) SetReady(ok bool) {
	if ok {
		s.state.CompareAndSwap(starting, ready)
	} else {
		s.state.CompareAndSwap(ready, starting)
	}
}

// Drain immediately rejects readiness requests while keeping liveness available.
func (s *Server) Drain() {
	for state := s.state.Load(); state < draining; state = s.state.Load() {
		if s.state.CompareAndSwap(state, draining) {
			return
		}
	}
}

// ServeHTTP handles GET and HEAD only. /healthz is the /livez compatibility path.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	var p *probe
	switch r.URL.Path {
	case "/healthz", "/livez":
		p = &s.live
	case "/readyz":
		p = &s.readyProbe
	default:
		http.NotFound(w, r)
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	allowed := func() bool {
		state := s.state.Load()
		if p == &s.readyProbe {
			return state == ready
		}
		return state != stopped
	}
	status, body := http.StatusOK, "ok\n"
	if !allowed() || !p.run(s.owner, r.Context()) || !allowed() {
		status, body = http.StatusServiceUnavailable, "unavailable\n"
	}
	w.WriteHeader(status)
	if r.Method != "HEAD" {
		_, _ = io.WriteString(w, body)
	}
}

// Start binds synchronously so that a bind error can abort application startup.
// Cancellation starts draining. Stop owns the final shutdown.
func (s *Server) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.server != nil || s.state.Load() >= draining {
		return errors.New("health: already started or stopped")
	}
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", s.address)
	if err != nil {
		return fmt.Errorf("health: listen: %w", err)
	}
	s.address = ln.Addr().String()
	s.server = &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: s.live.timeout + 5*time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	s.stopDrain = context.AfterFunc(ctx, s.Drain)
	go func() {
		err := s.server.Serve(ln)
		if !errors.Is(err, http.ErrServerClosed) {
			s.serveErr = err
			s.Drain()
		}
		close(s.done)
	}()
	return nil
}

// Addr returns the actual listen address after Start.
func (s *Server) Addr() string { s.mu.Lock(); defer s.mu.Unlock(); return s.address }

// Done closes when serving ends. Check Err to distinguish an unexpected exit.
func (s *Server) Done() <-chan struct{} { return s.done }

// Err returns the listener error once Done is closed, or nil while running.
func (s *Server) Err() error {
	select {
	case <-s.done:
		return s.serveErr
	default:
		return nil
	}
}

// Stop cancels outstanding checks and releases the listener. Repeated calls
// return the original result. In handler-only mode it does not close the host mux.
func (s *Server) Stop(ctx context.Context) error {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		s.state.Store(stopped)
		s.cancel()
		srv := s.server
		if s.stopDrain != nil {
			s.stopDrain()
		}
		s.mu.Unlock()
		if srv == nil {
			close(s.done)
			return
		}
		if err := srv.Shutdown(ctx); err != nil {
			s.stopErr = errors.Join(err, srv.Close())
		}
		<-s.done
		s.stopErr = errors.Join(s.stopErr, s.serveErr)
	})
	return s.stopErr
}
