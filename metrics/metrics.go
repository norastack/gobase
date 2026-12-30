// Package metrics provides private Prometheus registries, bounded HTTP
// instrumentation and lifecycle-safe registration of checked collectors.
package metrics

import (
	"errors"
	"net/http"
	"reflect"
	"slices"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	dto "github.com/prometheus/client_model/go"
)

var (
	ErrRegisterer = errors.New("metrics: missing registerer")
	ErrCollector  = errors.New("metrics: checked collector required")
	ErrUnregister = errors.New("metrics: cannot unregister collector")
)

// NewRegistry creates an empty registry without changing any global defaults.
func NewRegistry() *prometheus.Registry { return prometheus.NewRegistry() }

// Handler serves one explicitly selected gatherer. A missing gatherer returns
// 503 instead of exposing the process-wide default registry.
func Handler(g prometheus.Gatherer) http.Handler {
	if missing(g) {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	}
	// Scrape errors may include labels or internal dependency diagnostics.
	// Strip both partial results and errors before promhttp formats a response.
	safe := prometheus.GathererFunc(func() ([]*dto.MetricFamily, error) {
		families, err := g.Gather()
		if err != nil {
			return nil, errors.New("metrics unavailable")
		}
		return families, nil
	})
	return promhttp.HandlerFor(safe, promhttp.HandlerOpts{})
}

func missing(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Func, reflect.Slice, reflect.Map, reflect.Chan:
		return rv.IsNil()
	}
	return false
}

// checked drains Describe fully. Unchecked collectors cannot be unregistered.
func checked(c prometheus.Collector) bool {
	if missing(c) {
		return false
	}
	ch := make(chan *prometheus.Desc)
	go func() {
		defer close(ch)
		defer func() {
			if recover() != nil {
				ch <- nil
			}
		}()
		c.Describe(ch)
	}()
	seen, valid := false, true
	for d := range ch {
		seen = true
		valid = valid && d != nil
	}
	return seen && valid
}

// Register preflights checked collectors and rolls back its own registrations
// in reverse order on failure. The returned cleanup function is idempotent.
// Describe must be stable. The caller must own the registrations until cleanup,
// including exclusive control over re-registration of equivalent descriptors.
// Prometheus retains descriptor compatibility checks after Unregister.
func Register(reg prometheus.Registerer, collectors ...prometheus.Collector) (func() error, error) {
	if missing(reg) {
		return nil, ErrRegisterer
	}
	if len(collectors) == 0 {
		return nil, ErrCollector
	}
	collectors = slices.Clone(collectors)
	for _, c := range collectors {
		if !checked(c) {
			return nil, ErrCollector
		}
	}
	n := 0
	unregister := sync.OnceValue(func() error {
		var err error
		for i := n - 1; i >= 0; i-- {
			if !reg.Unregister(collectors[i]) {
				err = errors.Join(err, ErrUnregister)
			}
		}
		return err
	})
	for _, c := range collectors {
		if err := reg.Register(c); err != nil {
			return nil, errors.Join(err, unregister())
		}
		n++
	}
	return unregister, nil
}
