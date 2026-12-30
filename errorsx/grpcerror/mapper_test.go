package grpcerror_test

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/norastack/gobase/errorsx"
	"github.com/norastack/gobase/errorsx/grpcerror"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var entry = grpcerror.Entry{Kind: errorsx.Conflict, Reason: "Item.Conflict", WireReason: "ITEM_CONFLICT", Message: "Please refresh"}

func TestRoundtrip(t *testing.T) {
	m, err := grpcerror.New("example.test", entry)
	if err != nil {
		t.Fatal(err)
	}
	if m.Encode(nil) != nil || m.Decode(nil) != nil {
		t.Fatal("nil handling")
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			wire := m.Encode(errorsx.Wrap(entry.Kind, entry.Reason, errors.New("SYNTHETIC")))
			s := status.Convert(wire)
			if s.Code() != codes.Aborted || s.Message() != entry.Message || len(s.Details()) != 1 || strings.Contains(wire.Error(), "SYNTHETIC") {
				t.Error("unsafe wire")
				return
			}
			if info := s.Details()[0].(*errdetails.ErrorInfo); info.Reason != entry.WireReason || info.Domain != "example.test" || len(info.Metadata) != 0 {
				t.Error("detail")
			}
			out := m.Decode(fmt.Errorf("SYNTHETIC: %w", wire))
			e, ok := errorsx.Lookup(out)
			if !ok || e.Reason() != entry.Reason || e.Kind() != entry.Kind || !errors.Is(out, wire) {
				t.Error(out)
			}
		})
	}
	wg.Wait()
}

func TestDeny(t *testing.T) {
	m, err := grpcerror.New("example.test", entry)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []error{errors.New("SYNTHETIC"), status.Error(codes.NotFound, "SYNTHETIC"), errorsx.New(errorsx.Internal, "SYNTHETIC")} {
		if s := status.Convert(m.Encode(e)); s.Code() != codes.Internal || s.Message() != "Internal" || len(s.Details()) != 0 {
			t.Fatal("leak")
		}
	}
	s := status.Convert(m.Encode(errorsx.New(errorsx.NotFound, entry.Reason)))
	if s.Code() != codes.NotFound || len(s.Details()) != 0 {
		t.Fatal("kind mismatch")
	}
	d := &errdetails.ErrorInfo{Domain: "example.test", Reason: entry.WireReason}
	wrong, _ := status.New(codes.NotFound, "SYNTHETIC").WithDetails(d)
	dup, _ := status.New(codes.Aborted, "SYNTHETIC").WithDetails(d, d)
	other, _ := status.New(codes.Aborted, "SYNTHETIC").WithDetails(&errdetails.ErrorInfo{Domain: "other", Reason: entry.WireReason})
	for _, err := range []error{wrong.Err(), dup.Err(), other.Err(), errors.New("SYNTHETIC"), status.Error(codes.Unknown, "SYNTHETIC")} {
		e, ok := errorsx.Lookup(m.Decode(err))
		if !ok || e.Reason() == entry.Reason || strings.Contains(e.Error(), "SYNTHETIC") {
			t.Fatal("bad decode")
		}
	}
	if _, err := grpcerror.New("bad domain", entry); !errors.Is(err, grpcerror.ErrEntry) {
		t.Fatal(err)
	}
	if _, err := grpcerror.New("x", entry, entry); !errors.Is(err, grpcerror.ErrEntry) {
		t.Fatal(err)
	}
}

func ExampleMapper_Encode() {
	m, err := grpcerror.New("example.test", grpcerror.Entry{Kind: errorsx.NotFound, Reason: "ITEM_MISSING", Message: "Missing item"})
	if err != nil {
		panic(err)
	}
	s := status.Convert(m.Encode(errorsx.New(errorsx.NotFound, "ITEM_MISSING")))
	fmt.Println(s.Code(), s.Message())
	// Output: NotFound Missing item
}
