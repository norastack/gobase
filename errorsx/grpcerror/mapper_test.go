package grpcerror_test

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/norastack/gobase/errorsx"
	"github.com/norastack/gobase/errorsx/grpcerror"
	"github.com/norastack/gobase/errorsx/httperror"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/anypb"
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

func TestGenericStatusCannotAcquireBusinessReason(t *testing.T) {
	e := grpcerror.Entry{Kind: errorsx.NotFound, Reason: "NotFound", WireReason: "ITEM_MISSING", Message: "specific item"}
	m, err := grpcerror.New("example.test", e)
	if err != nil {
		t.Fatal(err)
	}
	h, err := httperror.New(httperror.Entry{Kind: e.Kind, Reason: e.Reason, Message: e.Message})
	if err != nil {
		t.Fatal(err)
	}
	valid := status.Convert(m.Encode(errorsx.New(e.Kind, e.Reason)))
	if got := h.Map(m.Decode(valid.Err())); got.Message != e.Message {
		t.Fatal(got)
	}
	info := valid.Proto().Details[0]
	bad := &anypb.Any{TypeUrl: info.TypeUrl, Value: []byte{255}}
	foreign, err := anypb.New(&errdetails.ErrorInfo{Domain: "other.test", Reason: e.WireReason})
	if err != nil {
		t.Fatal(err)
	}
	for _, details := range [][]*anypb.Any{nil, {bad}, {info, bad}, {bad, info}, {info, info}, {foreign}, {info, foreign}} {
		p := valid.Proto()
		p.Details = details
		wire := status.FromProto(p).Err()
		decoded := m.Decode(wire)
		c, ok := errorsx.Lookup(decoded)
		if !ok || c.Kind() != e.Kind || c.Reason() != "unknown" || !errors.Is(decoded, wire) {
			t.Fatal("lost generic status", c)
		}
		if got := h.Map(decoded); got.Status != 404 || got.Message != "Not Found" {
			t.Fatal(got)
		}
		if got := status.Convert(m.Encode(decoded)); got.Code() != codes.NotFound || got.Message() != "NotFound" || len(got.Details()) != 0 {
			t.Fatal(got)
		}
	}
}
