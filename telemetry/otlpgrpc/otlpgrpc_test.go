package otlpgrpc_test

import (
	"context"
	"encoding/pem"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	sdk "go.opentelemetry.io/otel/sdk/trace"
	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"

	"github.com/norastack/gobase/telemetry"
	"github.com/norastack/gobase/telemetry/otlpgrpc"
)

func ExampleNew() {
	factory, err := otlpgrpc.New(otlpgrpc.Config{Endpoint: "collector.example:4317", Timeout: time.Second})
	fmt.Println(factory != nil, err)
	// Output: true <nil>
}

type receiver struct {
	collector.UnimplementedTraceServiceServer
	count atomic.Int32
}

func (r *receiver) Export(_ context.Context, req *collector.ExportTraceServiceRequest) (*collector.ExportTraceServiceResponse, error) {
	for _, resource := range req.ResourceSpans {
		for _, scope := range resource.ScopeSpans {
			r.count.Add(int32(len(scope.Spans)))
		}
	}
	return &collector.ExportTraceServiceResponse{}, nil
}

func TestValidation(t *testing.T) {
	for _, bad := range []string{"", ":4317", "http://localhost:4317", "user@localhost:4317", "host:4317?secret", "localhost:0", "[127.0.0.1]:4317", "host:65536", "localhost:04317"} {
		if _, err := otlpgrpc.New(otlpgrpc.Config{Endpoint: bad, Timeout: time.Second}); err != telemetry.ErrConfig {
			t.Fatal(bad)
		}
	}
	factory, err := otlpgrpc.New(otlpgrpc.Config{Endpoint: "[::1]:4317", Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := factory(ctx); err != context.Canceled {
		t.Fatal(err)
	}
	e, err := factory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestLocalExport(t *testing.T) {
	t.Run("plain", localExport)
	t.Run("environmentCertificate", func(t *testing.T) {
		server := httptest.NewTLSServer(nil)
		defer server.Close()
		path := filepath.Join(t.TempDir(), "test.pem")
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("OTEL_EXPORTER_OTLP_TRACES_CERTIFICATE", path)
		localExport(t)
	})
}

func localExport(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	r := &receiver{}
	collector.RegisterTraceServiceServer(server, r)
	served := make(chan error, 1)
	go func() { served <- server.Serve(l) }()
	defer func() {
		server.Stop()
		if err := <-served; err != nil && err != grpc.ErrServerStopped {
			t.Error(err)
		}
	}()
	factory, err := otlpgrpc.New(otlpgrpc.Config{Endpoint: l.Addr().String(), Timeout: 3 * time.Second, Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := telemetry.New(telemetry.Config{Service: "test", Sampler: sdk.AlwaysSample(), Exporter: factory, QueueSize: 10, BatchSize: 5, BatchTimeout: time.Second, ExportTimeout: 3 * time.Second, ShutdownTimeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	p, err := tr.Provider()
	if err != nil {
		t.Fatal(err)
	}
	_, span := p.Tracer("test").Start(t.Context(), "local")
	span.End()
	if err := tr.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if r.count.Load() != 1 || tr.ExportFailures() != 0 {
		t.Fatal(r.count.Load(), tr.ExportFailures())
	}
}
