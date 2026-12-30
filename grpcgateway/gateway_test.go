package grpcgateway_test

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/norastack/gobase/grpcgateway"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	pb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

const target = "passthrough:///memory"

func register(_ context.Context, m *runtime.ServeMux, conn *grpc.ClientConn) error {
	return m.HandlePath("GET", "/check", func(w http.ResponseWriter, r *http.Request, _ map[string]string) {
		_, enc := runtime.MarshalerForRequest(m, r)
		if r.URL.Query().Has("fail") {
			runtime.HTTPError(r.Context(), m, enc, w, r, status.Error(codes.PermissionDenied, "SYNTHETIC"))
			return
		}
		v, err := pb.NewHealthClient(conn).Check(r.Context(), &pb.HealthCheckRequest{})
		if err != nil {
			runtime.HTTPError(r.Context(), m, enc, w, r, err)
			return
		}
		_ = enc.NewEncoder(w).Encode(v)
	})
}

func TestGateway(t *testing.T) {
	l := bufconn.Listen(1 << 20)
	s := grpc.NewServer()
	h := health.NewServer()
	pb.RegisterHealthServer(s, h)
	go s.Serve(l)
	defer s.Stop()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dial := func(ctx context.Context, _ string) (net.Conn, error) { return l.DialContext(ctx) }
	for _, numbers := range []bool{true, false} {
		cfg := grpcgateway.Config{Target: target, Plaintext: true, Dialer: dial, UseEnumNumbers: numbers}
		g, err := grpcgateway.New(ctx, cfg, register)
		if err != nil {
			t.Fatal(err)
		}
		h.SetServingStatus("", pb.HealthCheckResponse_NOT_SERVING)
		if !errors.Is(g.Check(ctx, ""), grpcgateway.ErrNotServing) {
			t.Fatal("unhealthy")
		}
		h.SetServingStatus("", pb.HealthCheckResponse_SERVING)
		if err = g.Check(ctx, ""); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 12 {
			wg.Go(func() {
				w := httptest.NewRecorder()
				g.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", "/check", nil))
				if w.Code != 200 || strings.Contains(w.Body.String(), "SERVING") == numbers || numbers && !strings.Contains(w.Body.String(), "1") {
					t.Error(w.Body.String())
				}
			})
		}
		wg.Wait()
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("GET", "/check?fail", nil))
		if w.Code != 403 || strings.Contains(w.Body.String(), "SYNTHETIC") {
			t.Fatal(w.Code, w.Body)
		}
		for range 16 {
			wg.Go(func() {
				if err := g.Close(); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if !errors.Is(g.Check(ctx, ""), grpcgateway.ErrClosed) {
			t.Fatal("closed")
		}
		w = httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("GET", "/check", nil))
		if w.Code != 503 {
			t.Fatal(w.Code)
		}
	}
}

func TestOwnership(t *testing.T) {
	shared, err := grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer shared.Close()
	var seen *grpc.ClientConn
	root := errors.New("register")
	fail := func(_ context.Context, _ *runtime.ServeMux, c *grpc.ClientConn) error { seen = c; return root }
	if _, err = grpcgateway.New(t.Context(), grpcgateway.Config{Target: target, Plaintext: true}, fail); !errors.Is(err, root) || seen.GetState() != connectivity.Shutdown {
		t.Fatal("owned rollback")
	}
	cfg := grpcgateway.Config{Conn: shared}
	if _, err = grpcgateway.New(t.Context(), cfg, fail); !errors.Is(err, root) || seen.GetState() == connectivity.Shutdown {
		t.Fatal("borrowed rollback")
	}
	g, err := grpcgateway.New(t.Context(), cfg, register)
	if err != nil {
		t.Fatal(err)
	}
	if err = g.Close(); err != nil || shared.GetState() == connectivity.Shutdown {
		t.Fatal("borrowed close")
	}
	for _, cfg := range []grpcgateway.Config{{}, {Target: target}, {Conn: shared, Target: target}, {Target: target, TLS: &tls.Config{}}, {Target: target, TLS: &tls.Config{ServerName: "example.invalid"}, Plaintext: true}} {
		if _, err = grpcgateway.New(t.Context(), cfg, register); !errors.Is(err, grpcgateway.ErrConfig) {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err = grpcgateway.New(ctx, grpcgateway.Config{Target: target, TLS: &tls.Config{ServerName: "example.invalid"}}, func(_ context.Context, _ *runtime.ServeMux, c *grpc.ClientConn) error { cancel(); seen = c; return nil }); !errors.Is(err, context.Canceled) || seen.GetState() != connectivity.Shutdown {
		t.Fatal("startup cancel")
	}
}

func ExampleNew() {
	g, err := grpcgateway.New(context.Background(), grpcgateway.Config{Target: "passthrough:///unused", TLS: &tls.Config{ServerName: "example.invalid"}}, register)
	if err != nil {
		panic(err)
	}
	defer g.Close()
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("GET", "/absent", nil))
	fmt.Println(w.Code)
	// Output: 404
}
