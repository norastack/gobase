package telemetry_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/norastack/gobase/telemetry"
)

func ExampleNew() {
	cfg := telemetry.Config{
		Service: "sample", Sampler: sdk.ParentBased(sdk.TraceIDRatioBased(0.1)),
		Exporter:  func(context.Context) (sdk.SpanExporter, error) { return tracetest.NewNoopExporter(), nil },
		QueueSize: 64, BatchSize: 8, BatchTimeout: time.Second, ExportTimeout: time.Second, ShutdownTimeout: 2 * time.Second,
	}
	tracing, err := telemetry.New(cfg)
	if err != nil {
		panic(err)
	}
	ctx := context.Background()
	if err := tracing.Start(ctx); err != nil {
		panic(err)
	}
	provider, err := tracing.Provider()
	if err != nil {
		panic(err)
	}
	_, span := provider.Tracer("example").Start(ctx, "read")
	span.End()
	fmt.Println(tracing.Stop(ctx))
	// Output: <nil>
}

type exporter struct {
	stops, sent atomic.Int32
	fail        bool
	block       chan struct{}
}

func (e *exporter) ExportSpans(_ context.Context, spans []sdk.ReadOnlySpan) error {
	e.sent.Add(int32(len(spans)))
	if e.fail {
		return errors.New("private")
	}
	return nil
}
func (e *exporter) Shutdown(ctx context.Context) error {
	e.stops.Add(1)
	if e.block != nil {
		close(e.block)
		<-ctx.Done()
		return ctx.Err()
	}
	if e.fail {
		return errors.New("private")
	}
	return nil
}

func config(e sdk.SpanExporter) telemetry.Config {
	return telemetry.Config{Service: "sample", Sampler: sdk.AlwaysSample(), Exporter: func(context.Context) (sdk.SpanExporter, error) { return e, nil },
		QueueSize: 128, BatchSize: 16, BatchTimeout: time.Second, ExportTimeout: time.Second, ShutdownTimeout: 2 * time.Second}
}
func TestOwned(t *testing.T) {
	global := otel.GetTracerProvider()
	for _, sample := range []bool{true, false} {
		e := &exporter{}
		c := config(e)
		if !sample {
			c.Sampler = sdk.NeverSample()
		}
		tr, err := telemetry.New(c)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tr.Provider(); err != telemetry.ErrState {
			t.Fatal(err)
		}
		if err := tr.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := tr.Start(t.Context()); err != telemetry.ErrState {
			t.Fatal(err)
		}
		p, err := tr.Provider()
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 32 {
			wg.Go(func() {
				_, span := p.Tracer("test").Start(t.Context(), "run")
				if span.IsRecording() != sample {
					t.Error("sample")
				}
				span.End()
			})
		}
		wg.Wait()
		for range 8 {
			wg.Go(func() {
				if err := tr.Stop(t.Context()); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if e.stops.Load() != 1 || sample && e.sent.Load() != 32 || !sample && e.sent.Load() != 0 {
			t.Fatal(e.stops.Load(), e.sent.Load())
		}
		if _, err := tr.Provider(); err != telemetry.ErrState {
			t.Fatal(err)
		}
	}
	if otel.GetTracerProvider() != global {
		t.Fatal("changed global")
	}
}

func TestBorrow(t *testing.T) {
	var nilProvider *sdk.TracerProvider
	if _, err := telemetry.Borrow(nilProvider); err != telemetry.ErrConfig {
		t.Fatal(err)
	}
	e := &exporter{}
	p := sdk.NewTracerProvider(sdk.WithSyncer(e))
	tr, err := telemetry.Borrow(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := tr.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if e.stops.Load() != 0 {
		t.Fatal("closed borrowed resource")
	}
	if err := p.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestFail(t *testing.T) {
	if _, err := telemetry.New(telemetry.Config{}); err != telemetry.ErrConfig {
		t.Fatal(err)
	}
	e := &exporter{fail: true}
	c := config(e)
	c.Exporter = func(context.Context) (sdk.SpanExporter, error) { return e, errors.New("private") }
	tr, err := telemetry.New(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Start(t.Context()); !errors.Is(err, telemetry.ErrStart) || !errors.Is(err, telemetry.ErrShutdown) || e.stops.Load() != 1 {
		t.Fatal(err)
	}
	tr, err = telemetry.New(config(e))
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
	_, span := p.Tracer("test").Start(t.Context(), "test")
	span.End()
	if err := tr.Stop(t.Context()); err != telemetry.ErrShutdown || tr.ExportFailures() != 1 {
		t.Fatal(err, tr.ExportFailures())
	}
}

func TestStopBudgets(t *testing.T) {
	e := &exporter{block: make(chan struct{})}
	c := config(e)
	c.ShutdownTimeout = 50 * time.Millisecond
	tr, err := telemetry.New(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := tr.Stop(ctx); err != context.Canceled {
		t.Fatal(err)
	}
	<-e.block
	if err := tr.Stop(t.Context()); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
	started := make(chan struct{})
	c.Exporter = func(ctx context.Context) (sdk.SpanExporter, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	tr, err = telemetry.New(c)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan error, 1)
	go func() { start <- tr.Start(t.Context()) }()
	<-started
	if err := tr.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-start; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

type slowExporter struct {
	exporter
	release     chan struct{}
	shutdownErr error
}

func (e *slowExporter) ExportSpans(ctx context.Context, _ []sdk.ReadOnlySpan) error {
	e.sent.Add(1)
	<-ctx.Done()
	return ctx.Err()
}
func (e *slowExporter) Shutdown(ctx context.Context) error {
	e.stops.Add(1)
	e.shutdownErr = ctx.Err()
	if e.release != nil {
		<-e.release
	}
	return nil
}

func TestDrainBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := new(slowExporter)
		c := config(e)
		c.BatchSize = 1
		c.ShutdownTimeout = 100 * time.Millisecond
		tr, err := telemetry.New(c)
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
		for range 3 {
			_, span := p.Tracer("test").Start(t.Context(), "run")
			span.End()
		}
		synctest.Wait()
		start := time.Now()
		if err := tr.Stop(t.Context()); err != context.DeadlineExceeded || time.Since(start) > c.ShutdownTimeout {
			t.Fatal(err, time.Since(start))
		}
		if err := tr.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		if e.sent.Load() != 1 || e.stops.Load() != 1 || e.shutdownErr != nil || tr.ExportFailures() != 1 {
			t.Fatal(e.sent.Load(), e.stops.Load(), e.shutdownErr, tr.ExportFailures())
		}
	})
}

func TestStopWaitsForRealCleanup(t *testing.T) {
	for _, partial := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			e := &slowExporter{release: make(chan struct{})}
			c := config(e)
			c.ShutdownTimeout = time.Nanosecond
			if partial {
				c.Exporter = func(context.Context) (sdk.SpanExporter, error) { return e, errors.New("partial") }
			}
			tr, err := telemetry.New(c)
			if err != nil {
				t.Fatal(err)
			}
			err = tr.Start(t.Context())
			if partial {
				if !errors.Is(err, telemetry.ErrStart) || !errors.Is(err, context.DeadlineExceeded) {
					t.Fatal(err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				p, err := tr.Provider()
				if err != nil {
					t.Fatal(err)
				}
				_, span := p.Tracer("test").Start(t.Context(), "run")
				span.End()
				if err := tr.Stop(t.Context()); err != context.DeadlineExceeded {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if err := tr.Stop(ctx); err != context.DeadlineExceeded || ctx.Err() == nil {
				t.Fatal(err, ctx.Err())
			}
			close(e.release)
			if err := tr.Stop(t.Context()); err != nil || e.stops.Load() != 1 {
				t.Fatal(err, e.stops.Load())
			}
		})
	}
}
