// Package telemetry manages instance-local OpenTelemetry tracing. It never
// installs global providers, propagators or error handlers.
package telemetry

import (
	"context"
	"errors"
	"reflect"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

var (
	ErrConfig   = errors.New("telemetry: invalid configuration")
	ErrState    = errors.New("telemetry: invalid lifecycle state")
	ErrExport   = errors.New("telemetry: export failed")
	ErrStart    = errors.New("telemetry: exporter startup failed")
	ErrShutdown = errors.New("telemetry: exporter shutdown failed")
)

// Factory transfers ownership of a new exporter to the caller. It must honor
// cancellation, including during startup.
type Factory func(context.Context) (sdk.SpanExporter, error)

// Config explicitly selects the sampler, bounded non-blocking queue and budgets.
type Config struct {
	Service                                      string
	Sampler                                      sdk.Sampler
	Exporter                                     Factory
	QueueSize, BatchSize                         int
	BatchTimeout, ExportTimeout, ShutdownTimeout time.Duration
}

// Tracing implements a single-use Start/Stop lifecycle.
type Tracing struct {
	cfg               Config
	borrowed          trace.TracerProvider
	failures          atomic.Uint64
	mu                sync.Mutex
	started, stopping bool
	cancel            context.CancelFunc
	provider          trace.TracerProvider
	done              chan struct{}
	stopErr           error
}

var serviceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

func missing(v any) bool {
	if v == nil {
		return true
	}
	r := reflect.ValueOf(v)
	switch r.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Chan, reflect.Func, reflect.Slice:
		return r.IsNil()
	}
	return false
}

// New validates settings. The exporter is only created by Start.
func New(cfg Config) (*Tracing, error) {
	if !serviceName.MatchString(cfg.Service) || missing(cfg.Sampler) || cfg.Exporter == nil ||
		cfg.QueueSize <= 0 || cfg.QueueSize > 1<<20 || cfg.BatchSize <= 0 || cfg.BatchSize > cfg.QueueSize ||
		cfg.BatchTimeout <= 0 || cfg.ExportTimeout <= 0 || cfg.ShutdownTimeout <= 0 {
		return nil, ErrConfig
	}
	return &Tracing{cfg: cfg, done: make(chan struct{})}, nil
}

// Borrow wraps an externally managed provider without flushing or closing it.
func Borrow(provider trace.TracerProvider) (*Tracing, error) {
	if missing(provider) {
		return nil, ErrConfig
	}
	return &Tracing{borrowed: provider, done: make(chan struct{})}, nil
}

// Start initializes the provider. On failure any partial exporter is stopped.
func (t *Tracing) Start(ctx context.Context) error {
	t.mu.Lock()
	if t.started || t.stopping || t.done == nil {
		t.mu.Unlock()
		return ErrState
	}
	if err := ctx.Err(); err != nil {
		t.mu.Unlock()
		return err
	}
	t.started = true
	if t.borrowed != nil {
		t.provider = t.borrowed
		t.mu.Unlock()
		return nil
	}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	t.cancel = cancel
	t.mu.Unlock()
	c := t.cfg
	exporter, err := c.Exporter(run)
	t.mu.Lock()
	if err != nil || missing(exporter) || run.Err() != nil || t.stopping {
		t.stopping = true
		t.mu.Unlock()
		startErr := ErrStart
		if run.Err() != nil {
			startErr = run.Err()
		}
		if !missing(exporter) {
			cleanup, release := context.WithTimeout(context.Background(), c.ShutdownTimeout)
			defer release()
			closed := make(chan error, 1)
			go func() { closed <- clean(exporter.Shutdown(cleanup), ErrShutdown) }()
			select {
			case t.stopErr = <-closed:
			case <-cleanup.Done():
				t.stopErr = cleanup.Err()
			}
		}
		close(t.done)
		return errors.Join(startErr, t.stopErr)
	}
	processor := sdk.WithBatcher(&counted{SpanExporter: exporter, failures: &t.failures},
		sdk.WithMaxQueueSize(c.QueueSize), sdk.WithMaxExportBatchSize(c.BatchSize),
		sdk.WithBatchTimeout(c.BatchTimeout), sdk.WithExportTimeout(c.ExportTimeout))
	t.provider = sdk.NewTracerProvider(sdk.WithResource(resource.NewSchemaless(attribute.String("service.name", c.Service))),
		sdk.WithSampler(c.Sampler), sdk.WithoutPanicRecording(), processor)
	t.mu.Unlock()
	return nil
}

// Provider returns a usable provider only between successful Start and Stop.
func (t *Tracing) Provider() (trace.TracerProvider, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.provider == nil || t.stopping {
		return nil, ErrState
	}
	return t.provider, nil
}

// ExportFailures counts failed export batches for an owned provider. It does
// not count unsampled spans or queue drops inside the SDK.
func (t *Tracing) ExportFailures() uint64 { return t.failures.Load() }

// Stop initiates one shutdown with its own finite budget. ctx bounds this
// caller's wait. Later calls observe the same result, including any timeout.
func (t *Tracing) Stop(ctx context.Context) error {
	t.mu.Lock()
	if !t.started {
		t.stopping = true
		t.mu.Unlock()
		return nil
	}
	if !t.stopping {
		t.stopping = true
		switch {
		case t.borrowed != nil:
			close(t.done)
		case t.provider == nil:
			t.cancel()
		default:
			provider := t.provider.(*sdk.TracerProvider)
			go func() {
				cleanup, cancel := context.WithTimeout(context.Background(), t.cfg.ShutdownTimeout)
				defer cancel()
				t.stopErr = clean(provider.Shutdown(cleanup), ErrShutdown)
				close(t.done)
			}()
		}
	}
	t.mu.Unlock()
	select {
	case <-t.done:
		return t.stopErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func clean(err, category error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return category
}

type counted struct {
	sdk.SpanExporter
	failures *atomic.Uint64
}

func (e *counted) ExportSpans(ctx context.Context, spans []sdk.ReadOnlySpan) error {
	err := e.SpanExporter.ExportSpans(ctx, spans)
	if err != nil {
		e.failures.Add(1)
	}
	return clean(err, ErrExport)
}
func (e *counted) Shutdown(ctx context.Context) error {
	return clean(e.SpanExporter.Shutdown(ctx), ErrShutdown)
}
