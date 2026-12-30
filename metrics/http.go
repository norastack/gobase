package metrics

import (
	"bufio"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/felixge/httpsnoop"
	"github.com/prometheus/client_golang/prometheus"
)

// HTTPConfig lists trusted route templates, without HTTP method prefixes.
// Patterns outside Routes, including all patterns when empty, become "unmatched".
// Pattern defaults to Request.Pattern and is called after the handler returns.
// Buckets are strictly increasing, positive durations in seconds.
type HTTPConfig struct {
	Namespace string
	Routes    []string
	Pattern   func(*http.Request) string
	Buckets   []float64
}

// HTTP instruments multiple handlers within one registry.
type HTTP struct {
	routes     map[string]struct{}
	pattern    func(*http.Request) string
	requests   *prometheus.CounterVec
	duration   *prometheus.HistogramVec
	active     prometheus.Gauge
	unregister func() error
}

var namespacePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// NewHTTP validates the entire configuration and registers three collectors.
// Empty Namespace uses unprefixed names. Empty Buckets uses Prometheus defaults.
func NewHTTP(reg prometheus.Registerer, cfg HTTPConfig) (*HTTP, error) {
	if cfg.Namespace != "" && !namespacePattern.MatchString(cfg.Namespace) {
		return nil, errors.New("metrics: invalid namespace")
	}
	if len(cfg.Routes) > 256 || len(cfg.Buckets) > 64 {
		return nil, errors.New("metrics: too many routes or buckets")
	}
	routes := make(map[string]struct{}, len(cfg.Routes))
	for _, route := range cfg.Routes {
		if route == "" || !utf8.ValidString(route) || strings.ContainsAny(route, " \r\n\t?#") || route == "unmatched" {
			return nil, errors.New("metrics: invalid route template")
		}
		if _, ok := routes[route]; ok {
			return nil, errors.New("metrics: duplicate route template")
		}
		routes[route] = struct{}{}
	}
	prev := 0.0
	for _, b := range cfg.Buckets {
		if b <= prev || math.IsInf(b, 0) || math.IsNaN(b) {
			return nil, errors.New("metrics: invalid duration buckets")
		}
		prev = b
	}
	if cfg.Pattern == nil {
		cfg.Pattern = func(r *http.Request) string { return r.Pattern }
	}
	h := &HTTP{
		routes: routes, pattern: cfg.Pattern,
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: cfg.Namespace, Name: "http_requests_total", Help: "Completed HTTP requests."}, []string{"method", "route", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{Namespace: cfg.Namespace, Name: "http_request_duration_seconds", Help: "HTTP handler duration in seconds.", Buckets: slices.Clone(cfg.Buckets)}, []string{"method", "route"}),
		active:   prometheus.NewGauge(prometheus.GaugeOpts{Namespace: cfg.Namespace, Name: "http_requests_in_flight", Help: "Currently active HTTP requests."}),
	}
	unregister, err := Register(reg, h.requests, h.duration, h.active)
	if err != nil {
		return nil, err
	}
	h.unregister = unregister
	return h, nil
}

// Close unregisters this instrumentation. It is safe to call more than once.
func (h *HTTP) Close() error { return h.unregister() }

func methodLabel(method string) string {
	switch method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "CONNECT", "TRACE":
		return method
	}
	return "OTHER"
}

func (h *HTTP) routeLabel(r *http.Request) string {
	pattern := h.pattern(r)
	if i := strings.IndexAny(pattern, " \t"); i >= 0 {
		pattern = strings.TrimLeft(pattern[i:], " \t")
	}
	if _, ok := h.routes[pattern]; ok {
		return pattern
	}
	return "unmatched"
}

// Middleware preserves optional ResponseWriter interfaces, reports duration
// through the end of streaming and does not intercept panics.
func (h *HTTP) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := methodLabel(r.Method)
		start := time.Now()
		h.active.Inc()
		defer h.active.Dec()
		var response responseStatus
		completed := false
		defer func() {
			status := response.label(completed)
			duration := time.Since(start).Seconds()
			route := h.routeLabel(r)
			h.requests.WithLabelValues(method, route, status).Inc()
			h.duration.WithLabelValues(method, route).Observe(duration)
		}()
		next.ServeHTTP(response.wrap(w), r)
		completed = true
	})
}

type responseStatus struct {
	code     int
	hijacked bool
}

func (s *responseStatus) label(completed bool) string {
	if s.code == 0 {
		if s.hijacked {
			return "hijacked"
		}
		if !completed {
			return "panic"
		}
		return "200"
	}
	if http.StatusText(s.code) == "" {
		return "other"
	}
	return strconv.Itoa(s.code)
}

func (s *responseStatus) record(code int) {
	if s.code == 0 && !s.hijacked && (code >= 200 || code == http.StatusSwitchingProtocols) {
		s.code = code
	}
}

func (s *responseStatus) wrap(w http.ResponseWriter) http.ResponseWriter {
	return httpsnoop.Wrap(w, httpsnoop.Hooks{
		WriteHeader: func(next httpsnoop.WriteHeaderFunc) httpsnoop.WriteHeaderFunc {
			return func(code int) { next(code); s.record(code) }
		},
		Write: func(next httpsnoop.WriteFunc) httpsnoop.WriteFunc {
			return func(p []byte) (int, error) { n, err := next(p); s.record(200); return n, err }
		},
		ReadFrom: func(next httpsnoop.ReadFromFunc) httpsnoop.ReadFromFunc {
			return func(r io.Reader) (int64, error) {
				n, err := next(r)
				if n > 0 {
					s.record(200)
				}
				return n, err
			}
		},
		Flush: func(next httpsnoop.FlushFunc) httpsnoop.FlushFunc {
			return func() { next(); s.record(200) }
		},
		FlushError: func(next httpsnoop.FlushErrorFunc) httpsnoop.FlushErrorFunc {
			return func() error {
				err := next()
				if err == nil {
					s.record(200)
				}
				return err
			}
		},
		Hijack: func(next httpsnoop.HijackFunc) httpsnoop.HijackFunc {
			return func() (net.Conn, *bufio.ReadWriter, error) {
				conn, rw, err := next()
				if err == nil {
					s.hijacked = true
				}
				return conn, rw, err
			}
		},
	})
}
