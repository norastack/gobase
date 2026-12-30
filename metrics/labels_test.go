package metrics

import (
	"net/http"
	"testing"
)

func BenchmarkHTTPLabels(b *testing.B) {
	h, err := NewHTTP(NewRegistry(), HTTPConfig{Routes: []string{"/items/{id}"}})
	if err != nil {
		b.Fatal(err)
	}
	defer func() {
		if err := h.Close(); err != nil {
			b.Error(err)
		}
	}()
	for _, tc := range []struct{ name, pattern string }{
		{"space", "GET /items/{id}"}, {"tab", "GET\t/items/{id}"}, {"unmatched", "GET /other"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			req := &http.Request{Method: "GET", Pattern: tc.pattern}
			b.ReportAllocs()
			for b.Loop() {
				methodLabel(req.Method)
				h.routeLabel(req)
			}
		})
	}
}
