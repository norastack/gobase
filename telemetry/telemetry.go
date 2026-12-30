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

	"github.com/norastack/gobase/internal/ctxcheck"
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
	cleanup           context.Context
	release           context.CancelFunc
	batches           *counted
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
	if err := ctxcheck.Err(ctx); err != nil {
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
	if startErr := ctxcheck.Err(run); err != nil || missing(exporter) || startErr != nil || t.stopping {
		if !t.stopping {
			t.beginShutdown()
		}
		t.mu.Unlock()
		if startErr == nil {
			startErr = ErrStart
		}
		if missing(exporter) {
			t.finish(nil)
		} else {
			go func() { t.finish(exporter.Shutdown(t.cleanup)) }()
		}
		return errors.Join(startErr, t.wait(ctx, t.cleanup.Done()))
	}
	t.batches = &counted{SpanExporter: exporter, failures: &t.failures}
	processor := sdk.WithBatcher(t.batches,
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

// Stop initiates shutdown once. The initiating call waits up to ShutdownTimeout.
// Later calls wait for actual completion. Each caller may shorten its own wait
// with ctx. A timeout cannot guarantee delivery of pending spans.
func (t *Tracing) Stop(ctx context.Context) error {
	t.mu.Lock()
	if !t.started {
		t.stopping = true
		t.mu.Unlock()
		return nil
	}
	var timeout <-chan struct{}
	if !t.stopping {
		if t.borrowed != nil {
			t.stopping = true
			close(t.done)
		} else {
			t.beginShutdown()
			timeout = t.cleanup.Done()
			if t.provider == nil {
				t.cancel()
			} else {
				provider := t.provider.(*sdk.TracerProvider)
				// An expired context lets the SDK skip the processor altogether.
				// Always join its worker. The exporter enforces the shared budget.
				go func() { t.finish(provider.Shutdown(context.Background())) }()
			}
		}
	}
	t.mu.Unlock()
	err := t.wait(ctx, timeout)
	if timeout != nil && err == nil && t.batches != nil && t.batches.truncated.Load() {
		return context.DeadlineExceeded
	}
	return err
}

// beginShutdown runs under mu, including when Stop races a slow factory.
func (t *Tracing) beginShutdown() {
	t.stopping = true
	t.cleanup, t.release = context.WithTimeout(context.Background(), t.cfg.ShutdownTimeout)
	if t.batches != nil {
		t.batches.drain(t.cleanup, t.cfg.ShutdownTimeout)
	}
}

func (t *Tracing) finish(err error) {
	t.stopErr = clean(err, ErrShutdown)
	close(t.done)
	t.release()
}

func (t *Tracing) wait(ctx context.Context, timeout <-chan struct{}) error {
	select {
	case <-t.done:
		return t.stopErr
	case <-ctx.Done():
		return ctx.Err()
	case <-timeout:
		select {
		case <-t.done:
			return t.stopErr
		default:
			return context.DeadlineExceeded
		}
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

// The SDK serializes batches but uses a separate background context for
// draining. Link the current export and all subsequent batches to one cutoff.
type counted struct {
	sdk.SpanExporter
	failures  *atomic.Uint64
	truncated atomic.Bool
	mu        sync.Mutex
	active    context.CancelFunc
	cleanup   context.Context
	cutoff    context.Context
	cancel    context.CancelFunc
}

func (e *counted) drain(cleanup context.Context, budget time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cleanup = cleanup
	deadline, _ := cleanup.Deadline()
	// Reserve the last tenth for exporter shutdown.
	e.cutoff, e.cancel = context.WithDeadline(cleanup, deadline.Add(-budget/10))
	if e.active != nil {
		context.AfterFunc(e.cutoff, e.active)
	}
}

func (e *counted) ExportSpans(ctx context.Context, spans []sdk.ReadOnlySpan) error {
	e.mu.Lock()
	var cancel context.CancelFunc
	if e.cutoff != nil {
		if ctxcheck.Err(e.cutoff) != nil {
			e.truncated.Store(true)
			e.mu.Unlock()
			return nil // Discard remaining queued batches after the drain cutoff.
		}
		deadline, _ := e.cutoff.Deadline()
		ctx, cancel = context.WithDeadline(ctx, deadline)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	e.active = cancel
	e.mu.Unlock()
	defer func() {
		cancel()
		e.mu.Lock()
		if e.cutoff != nil && ctxcheck.Err(e.cutoff) != nil {
			e.truncated.Store(true)
		}
		e.active = nil
		e.mu.Unlock()
	}()
	if err := ctxcheck.Err(ctx); err != nil {
		return err
	}
	err := e.SpanExporter.ExportSpans(ctx, spans)
	if err != nil {
		e.failures.Add(1)
	}
	return clean(err, ErrExport)
}

func (e *counted) Shutdown(ctx context.Context) error {
	e.mu.Lock()
	if e.cleanup != nil {
		ctx = e.cleanup
		e.cancel()
	}
	e.mu.Unlock()
	return clean(e.SpanExporter.Shutdown(ctx), ErrShutdown)
}
