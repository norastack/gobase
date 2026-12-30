package kafkaclient

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"
	"github.com/segmentio/kafka-go/protocol/metadata"
)

type blockedMetadata struct {
	entered, release chan struct{}
	sendErr          error
}

func (m blockedMetadata) RoundTrip(ctx context.Context, _ net.Addr, req kafka.Request) (kafka.Response, error) {
	if _, ok := req.(*metadata.Request); !ok {
		return nil, m.sendErr
	}
	close(m.entered)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-m.release:
		return &metadata.Response{Topics: []metadata.ResponseTopic{{Name: "events", Partitions: []metadata.ResponsePartition{{}}}}}, nil
	}
}

func TestShutdownDuringFirstWrite(t *testing.T) {
	for _, mode := range []string{"sync", "async", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			writeCtx, cancelWrite := context.WithCancel(ctx)
			defer cancelWrite()
			m := blockedMetadata{make(chan struct{}), make(chan struct{}), errors.New("produce failed")}
			callback := make(chan error, 1)
			releaseCallback := make(chan struct{})
			w, err := NewWriter(WriterConfig{Config: cfg(), RequiredAcks: new(kafka.RequireOne), BatchSize: 1, MaxAttempts: 1, Async: mode == "async",
				Completion: func(_ []kafka.Message, e error) {
					callback <- e
					select {
					case <-releaseCallback:
					case <-ctx.Done():
					}
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			w.writer.Transport = m
			sent := make(chan error, 1)
			go func() { sent <- w.WriteMessages(writeCtx, kafka.Message{Value: []byte("first")}) }()
			select {
			case <-m.entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			short, stop := context.WithTimeout(ctx, 10*time.Millisecond)
			defer stop()
			if err = w.Shutdown(short); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("waiting for metadata", err)
			}
			if err = w.WriteMessages(ctx); !errors.Is(err, io.ErrClosedPipe) {
				t.Fatal("accepted post-shutdown write", err)
			}
			closed := make(chan error, 2)
			go func() { closed <- w.Close() }()
			go func() { closed <- w.Shutdown(ctx) }()
			close(m.release)
			select {
			case err := <-callback:
				if !errors.Is(err, m.sendErr) {
					t.Fatal("callback", err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if mode == "cancel" {
				cancelWrite()
			}
			if mode == "sync" {
				close(releaseCallback)
			}
			select {
			case err := <-sent:
				switch mode {
				case "cancel":
					if !errors.Is(err, context.Canceled) {
						t.Fatal(err)
					}
				case "async":
					if err != nil {
						t.Fatal(err)
					}
				case "sync":
					var failures kafka.WriteErrors
					if !errors.As(err, &failures) || len(failures) != 1 || !errors.Is(failures[0], m.sendErr) {
						t.Fatal(err)
					}
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if mode != "sync" {
				select {
				case err := <-closed:
					t.Fatal("closed before completion", err)
				default:
				}
				close(releaseCallback)
			}
			for range 2 {
				select {
				case err := <-closed:
					if err != nil {
						t.Fatal(err)
					}
				case <-ctx.Done():
					t.Fatal("shutdown stuck", ctx.Err())
				}
			}
			if err = w.Shutdown(short); err != nil {
				t.Fatal("completed result not retained", err)
			}
		})
	}
}

type mapBalancer map[string]int
type sliceBalancer []int
type chanBalancer chan int

func (mapBalancer) Balance(kafka.Message, ...int) int   { return 0 }
func (sliceBalancer) Balance(kafka.Message, ...int) int { return 0 }
func (chanBalancer) Balance(kafka.Message, ...int) int  { return 0 }

func TestBalancer(t *testing.T) {
	c := WriterConfig{Config: cfg(), RequiredAcks: new(kafka.RequireOne)}
	for _, balancer := range []kafka.Balancer{(*kafka.Hash)(nil), kafka.BalancerFunc(nil), mapBalancer(nil), sliceBalancer(nil), chanBalancer(nil)} {
		c.Balancer = balancer
		if w, err := NewWriter(c); w != nil || !errors.Is(err, ErrConfig) {
			t.Fatalf("typed nil %T: %v", balancer, err)
		}
	}
	for _, balancer := range []kafka.Balancer{nil, &kafka.Hash{}} {
		c.Balancer = balancer
		w, err := NewWriter(c)
		if err != nil {
			t.Fatal(err)
		}
		defer closeKafka(t, w)
		b := w.writer.Balancer
		msg := kafka.Message{Key: []byte("id"), Value: []byte("body")}
		first, second := b.Balance(msg, 0, 1), b.Balance(msg, 0, 1)
		if balancer == nil {
			if _, ok := b.(*kafka.LeastBytes); !ok || first == second {
				t.Fatal("default balancer changed")
			}
			continue
		}
		if b != balancer || first != second {
			t.Fatal("unstable key")
		}
		unkeyed := b.Balance(kafka.Message{}, 0, 1)
		if unkeyed == b.Balance(kafka.Message{}, 0, 1) {
			t.Fatal("nil key not rotating")
		}
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() {
				if got := b.Balance(msg, 0, 1); got != first {
					t.Error("unstable concurrent key")
				}
			})
		}
		wg.Wait()
	}
}

// No broker I/O or encoding. RequireNone expects no produce response.
type localTransport struct{}

func (localTransport) RoundTrip(_ context.Context, _ net.Addr, req kafka.Request) (kafka.Response, error) {
	if _, ok := req.(*metadata.Request); ok {
		return &metadata.Response{Topics: []metadata.ResponseTopic{{Name: "events", Partitions: make([]metadata.ResponsePartition, 2)}}}, nil
	}
	return nil, nil
}

func BenchmarkWriterSend(b *testing.B) {
	w, err := NewWriter(WriterConfig{Config: cfg(), RequiredAcks: new(kafka.RequireNone), Balancer: &kafka.Hash{}, BatchSize: 1})
	if err != nil {
		b.Fatal(err)
	}
	defer func() {
		if err := w.Close(); err != nil {
			b.Error(err)
		}
	}()
	w.writer.Transport = localTransport{}
	msg := kafka.Message{Key: []byte("id"), Value: []byte("payload")}
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		if err := w.WriteMessages(ctx, msg); err != nil {
			b.Fatal(err)
		}
	}
}
