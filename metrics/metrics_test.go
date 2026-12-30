package metrics_test

import (
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/norastack/gobase/metrics"
)

func ExampleNewHTTP() {
	registry := metrics.NewRegistry()
	instrument, err := metrics.NewHTTP(registry, metrics.HTTPConfig{Routes: []string{"/articles/{name}"}})
	if err != nil {
		panic(err)
	}
	defer func() {
		if err := instrument.Close(); err != nil {
			panic(err)
		}
	}()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /articles/{name}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	instrument.Middleware(mux).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/articles/guide", nil))
	rec := httptest.NewRecorder()
	metrics.Handler(registry).ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	fmt.Println(strings.Contains(rec.Body.String(), `route="/articles/{name}"`))
	// Output: true
}

type unchecked struct{ panics bool }

func (u unchecked) Describe(chan<- *prometheus.Desc) {
	if u.panics {
		panic("describe")
	}
}
func (unchecked) Collect(chan<- prometheus.Metric) {}

type failing struct {
	registered, removed []prometheus.Collector
	failure             error
}

func (f *failing) Register(c prometheus.Collector) error {
	if len(f.registered) == 2 {
		return f.failure
	}
	f.registered = append(f.registered, c)
	return nil
}
func (*failing) MustRegister(...prometheus.Collector) { panic("unexpected") }
func (f *failing) Unregister(c prometheus.Collector) bool {
	f.removed = append(f.removed, c)
	return len(f.removed) > 1
}

func gauge(name string) prometheus.Gauge {
	return prometheus.NewGauge(prometheus.GaugeOpts{Name: name, Help: "test"})
}

func TestRegister(t *testing.T) {
	f := &failing{failure: errors.New("registration failure")}
	a, b, c := gauge("a"), gauge("b"), gauge("c")
	var missing *prometheus.Registry
	if _, err := metrics.Register(missing, a); err != metrics.ErrRegisterer {
		t.Fatal(err)
	}
	for _, invalid := range []prometheus.Collector{nil, (*unchecked)(nil), unchecked{}, unchecked{true}} {
		if fn, err := metrics.Register(f, a, invalid); err != metrics.ErrCollector || fn != nil || len(f.registered) != 0 {
			t.Fatal(err)
		}
	}
	if fn, err := metrics.Register(f, a, b, c); fn != nil || !errors.Is(err, f.failure) || !errors.Is(err, metrics.ErrUnregister) || !slices.Equal(f.removed, []prometheus.Collector{b, a}) {
		t.Fatal(err, f.removed)
	}
	r := metrics.NewRegistry()
	owned := []prometheus.Collector{a}
	stop, err := metrics.Register(r, owned...)
	if err != nil {
		t.Fatal(err)
	}
	owned[0] = b
	if _, err := metrics.Register(r, b, gauge("a")); err == nil {
		t.Fatal("duplicate accepted")
	}
	all, err := r.Gather()
	if err != nil || len(all) != 1 || all[0].GetName() != "a" {
		t.Fatal(all, err)
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if err := stop(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	all, err = r.Gather()
	if err != nil || len(all) != 0 {
		t.Fatal(all, err)
	}
	w := httptest.NewRecorder()
	metrics.Handler(missing).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 503 {
		t.Fatal(w.Code)
	}
}

func scrape(t *testing.T, r *prometheus.Registry) string {
	t.Helper()
	w := httptest.NewRecorder()
	metrics.Handler(r).ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	return w.Body.String()
}

func TestBounded(t *testing.T) {
	r := metrics.NewRegistry()
	for _, cfg := range []metrics.HTTPConfig{
		{Namespace: "9bad"}, {Routes: []string{"a", "a"}}, {Routes: []string{"GET /abc"}}, {Routes: make([]string, 257)},
		{Buckets: []float64{.1, .1}}, {Buckets: []float64{math.NaN()}},
	} {
		if _, err := metrics.NewHTTP(r, cfg); err == nil {
			t.Fatal(cfg)
		}
	}
	h, err := metrics.NewHTTP(r, metrics.HTTPConfig{Namespace: "demo", Pattern: func(req *http.Request) string { return req.URL.Path }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metrics.NewHTTP(r, metrics.HTTPConfig{Namespace: "demo"}); err == nil {
		t.Fatal("duplicate")
	}
	handler := h.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Err() != nil {
			t.Error("unexpected cancellation")
		}
		w.WriteHeader(204)
	}))
	var wg sync.WaitGroup
	for i := range 1000 {
		wg.Go(func() {
			req := httptest.NewRequest(fmt.Sprintf("PRIVATE%d", i), fmt.Sprintf("/private/%d?q=private", i), nil)
			handler.ServeHTTP(httptest.NewRecorder(), req)
		})
	}
	wg.Wait()
	got := scrape(t, r)
	if strings.Contains(strings.ToLower(got), "private") || !strings.Contains(got, `demo_http_requests_total{method="OTHER",route="unmatched",status="204"} 1000`) || !strings.Contains(got, "demo_http_requests_in_flight 0") {
		t.Fatal(got)
	}
	for range 2 {
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if got := scrape(t, r); got != "" {
		t.Fatal(got)
	}
}

type hijacker struct{ http.ResponseWriter }

func (hijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) { return nil, nil, nil }

func TestStreaming(t *testing.T) {
	r := metrics.NewRegistry()
	h, err := metrics.NewHTTP(r, metrics.HTTPConfig{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	}()
	run := func(w http.ResponseWriter, fn func(http.ResponseWriter)) {
		h.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fn(w) })).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	}
	w := httptest.NewRecorder()
	run(w, func(w http.ResponseWriter) {
		w.(http.Flusher).Flush()
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, "data: example\n\n"); err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(400)
	})
	if !w.Flushed || w.Body.String() != "data: example\n\n" {
		t.Fatal(w)
	}
	run(hijacker{w}, func(w http.ResponseWriter) {
		if _, ok := w.(http.Flusher); ok {
			t.Fatal("added flusher")
		}
		if _, _, err := w.(http.Hijacker).Hijack(); err != nil {
			t.Fatal(err)
		}
	})
	run(httptest.NewRecorder(), func(w http.ResponseWriter) { w.WriteHeader(103); w.WriteHeader(202) })
	run(httptest.NewRecorder(), func(w http.ResponseWriter) { w.WriteHeader(101) })
	run(httptest.NewRecorder(), func(w http.ResponseWriter) { w.WriteHeader(599) })
	func() {
		defer func() {
			if recover() != "test" {
				t.Fatal("panic not propagated")
			}
		}()
		run(httptest.NewRecorder(), func(http.ResponseWriter) { panic("test") })
	}()
	got := scrape(t, r)
	for _, status := range []string{"200", "hijacked", "202", "101", "other", "panic"} {
		if !strings.Contains(got, `status="`+status+`"} 1`) {
			t.Fatal(got)
		}
	}
}

func TestScrapeErrorsAndNegotiation(t *testing.T) {
	reg := metrics.NewRegistry()
	stop, err := metrics.Register(reg, gauge("sample"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stop(); err != nil {
			t.Error(err)
		}
	}()
	failed := metrics.Handler(prometheus.GathererFunc(func() ([]*dto.MetricFamily, error) {
		partial, _ := reg.Gather()
		return partial, errors.New("private-diagnostic")
	}))
	w := httptest.NewRecorder()
	failed.ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	body := w.Body.String()
	if w.Code != 500 || strings.Contains(body, "private-diagnostic") || strings.Contains(body, "sample") || !strings.Contains(body, "metrics unavailable") {
		t.Fatal(w.Code, body)
	}
	server := httptest.NewServer(metrics.Handler(reg))
	defer server.Close()
	for _, method := range []string{"HEAD", "GET"} {
		req, err := http.NewRequest(method, server.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept-Encoding", "gzip")
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := resp.Body.Close(); err != nil {
				t.Error(err)
			}
		}()
		if resp.StatusCode != 200 || resp.Header.Get("Content-Encoding") != "gzip" {
			t.Fatal(resp.StatusCode, resp.Header)
		}
		if method == "HEAD" {
			if b, err := io.ReadAll(resp.Body); err != nil || len(b) != 0 {
				t.Fatal(err, string(b))
			}
			continue
		}
		z, err := gzip.NewReader(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(z)
		if err := z.Close(); err != nil {
			t.Error(err)
		}
		if err != nil || !strings.Contains(string(b), "sample 0") {
			t.Fatal(err, string(b))
		}
	}
}

func TestRouteMethodSeparator(t *testing.T) {
	r := metrics.NewRegistry()
	h, err := metrics.NewHTTP(r, metrics.HTTPConfig{Routes: []string{"/items/{id}"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	}()
	for _, sep := range []string{" ", "\t", " \t "} {
		mux := http.NewServeMux()
		mux.HandleFunc("GET"+sep+"/items/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
		h.Middleware(mux).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/items/1", nil))
	}
	if got := scrape(t, r); !strings.Contains(got, `http_requests_total{method="GET",route="/items/{id}",status="204"} 3`) {
		t.Fatal(got)
	}
}
