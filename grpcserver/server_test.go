package grpcserver_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/norastack/gobase/app"
	"github.com/norastack/gobase/grpcserver"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	pb "google.golang.org/grpc/health/grpc_health_v1"
)

var _ app.Lifecycle = (*grpcserver.Endpoint)(nil)
var _ app.Drainer = (*grpcserver.Endpoint)(nil)

func cfg() grpcserver.Config {
	return grpcserver.Config{Network: "tcp4", Addr: "127.0.0.1:0", Required: []string{"demo.Service"}}
}

func register(r grpc.ServiceRegistrar) error {
	d := pb.Health_ServiceDesc
	d.ServiceName = "demo.Service"
	r.RegisterService(&d, health.NewServer())
	d.ServiceName = "changed"
	return nil
}

func TestReject(t *testing.T) {
	for _, c := range []grpcserver.Config{{}, {Network: "tcp", Addr: "host:invalid"}, {Network: "tcp", Addr: ":0", Options: []grpc.ServerOption{nil}}} {
		if _, err := grpcserver.New(c, register); !errors.Is(err, grpcserver.ErrConfig) {
			t.Fatal(err)
		}
	}
	for _, f := range []grpcserver.Register{
		nil,
		func(r grpc.ServiceRegistrar) error {
			if err := register(r); err != nil {
				return err
			}
			return register(r)
		},
		func(r grpc.ServiceRegistrar) error { pb.RegisterHealthServer(r, health.NewServer()); return nil },
		func(r grpc.ServiceRegistrar) error { panic("bad generated registration") },
		func(r grpc.ServiceRegistrar) error { r.RegisterService(nil, nil); return nil },
		func(r grpc.ServiceRegistrar) error {
			if err := register(r); err != nil {
				return err
			}
			r.RegisterService(&grpc.ServiceDesc{ServiceName: "other", HandlerType: (*pb.HealthServer)(nil)}, struct{}{})
			return nil
		},
		func(r grpc.ServiceRegistrar) error {
			if err := register(r); err != nil {
				return err
			}
			r.RegisterService(&grpc.ServiceDesc{ServiceName: "other", HandlerType: (*pb.HealthServer)(nil)}, (*health.Server)(nil))
			return nil
		},
		func(r grpc.ServiceRegistrar) error {
			if err := register(r); err != nil {
				return err
			}
			r.RegisterService(&grpc.ServiceDesc{ServiceName: "other", HandlerType: (*pb.HealthServer)(nil), Methods: []grpc.MethodDesc{{}}}, health.NewServer())
			return nil
		},
		func(r grpc.ServiceRegistrar) error {
			if err := register(r); err != nil {
				return err
			}
			r.RegisterService(&grpc.ServiceDesc{ServiceName: "other", HandlerType: (*pb.HealthServer)(nil), Streams: []grpc.StreamDesc{{}}}, health.NewServer())
			return nil
		},
	} {
		if _, err := grpcserver.New(cfg(), f); !errors.Is(err, grpcserver.ErrRegistration) {
			t.Fatal(err)
		}
	}
}

func start(t *testing.T) (*grpcserver.Endpoint, pb.HealthClient) {
	t.Helper()
	e, err := grpcserver.New(cfg(), register)
	if err != nil {
		t.Fatal(err)
	}
	e.SetReady(true)
	if err = e.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = e.Stop(ctx)
	})
	c, err := grpc.NewClient("passthrough:///"+e.Addr(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	return e, pb.NewHealthClient(c)
}

func TestHealthAndStop(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	e, c := start(t)
	_, other := start(t)
	check := func(cli pb.HealthClient, status pb.HealthCheckResponse_ServingStatus) {
		for _, name := range []string{"", "demo.Service"} {
			res, err := cli.Check(ctx, &pb.HealthCheckRequest{Service: name})
			if err != nil || res.Status != status {
				t.Fatal(name, res, err)
			}
		}
	}
	check(c, pb.HealthCheckResponse_NOT_SERVING)
	e.SetReady(true)
	check(c, pb.HealthCheckResponse_SERVING)
	check(other, pb.HealthCheckResponse_NOT_SERVING)
	dup := cfg()
	dup.Addr = e.Addr()
	f, err := grpcserver.New(dup, register)
	if err != nil {
		t.Fatal(err)
	}
	var bind *net.OpError
	if !errors.As(f.Start(ctx), &bind) || !errors.As(f.Err(), &bind) {
		t.Fatal("bind failure")
	}
	if !errors.Is(e.Start(ctx), grpcserver.ErrStarted) {
		t.Fatal("duplicate start")
	}
	e.Drain()
	e.SetReady(true)
	check(c, pb.HealthCheckResponse_NOT_SERVING)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			e.SetReady(true)
			if err := e.Stop(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	select {
	case <-e.Stopped():
	case <-ctx.Done():
		t.Fatal("did not stop")
	}
	select {
	case <-e.Done():
	default:
		t.Fatal("Serve still running")
	}
	l, err := net.Listen("tcp4", e.Addr())
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestForcedWatch(t *testing.T) {
	e, c := start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	e.SetReady(true)
	stream, err := c.Watch(ctx, &pb.HealthCheckRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if r, err := stream.Recv(); err != nil || r.Status != pb.HealthCheckResponse_SERVING {
		t.Fatal(err)
	}
	e.Drain()
	if r, err := stream.Recv(); err != nil || r.Status != pb.HealthCheckResponse_NOT_SERVING {
		t.Fatal(err)
	}
	short, stop := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stop()
	if !errors.Is(e.Stop(short), context.DeadlineExceeded) {
		t.Fatal("lost deadline")
	}
	select {
	case <-e.Stopped():
	case <-ctx.Done():
		t.Fatal("force failed")
	}
	if _, err := stream.Recv(); err == nil {
		t.Fatal("watch still live")
	}
	if !errors.Is(e.Stop(ctx), context.DeadlineExceeded) {
		t.Fatal("deadline not retained")
	}
}

func TestStartCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for i := range 24 {
		e, err := grpcserver.New(cfg(), register)
		if err != nil {
			t.Fatal(err)
		}
		switch i {
		case 0:
			if !errors.Is(e.Start(ctx), context.Canceled) {
				t.Fatal("cancellation")
			}
		case 1:
			if e.Stop(ctx) != nil || !errors.Is(e.Start(t.Context()), grpcserver.ErrStarted) {
				t.Fatal("unstarted")
			}
		default:
			done := make(chan error, 1)
			go func() { done <- e.Start(t.Context()) }()
			if err := e.Stop(t.Context()); err != nil && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if err := <-done; err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, grpcserver.ErrStarted) {
				t.Fatal(err)
			}
		}
	}
}

func ExampleEndpoint() {
	e, err := grpcserver.New(grpcserver.Config{Network: "tcp4", Addr: "127.0.0.1:0"}, nil)
	if err != nil {
		panic(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err = e.Start(ctx); err != nil {
		panic(err)
	}
	e.SetReady(true)
	e.Drain()
	fmt.Println(e.Stop(ctx))
	// Output: <nil>
}
