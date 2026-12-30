package grpcserver

import (
	"errors"
	"reflect"
	"slices"

	"google.golang.org/grpc"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// ErrRegistration covers duplicate or malformed service declarations.
var ErrRegistration = errors.New("grpcserver: invalid or duplicate service")

// Register collects generated service registrations before grpc.NewServer.
// Register only synchronously. Do not retain or type-assert the registrar.
type Register func(grpc.ServiceRegistrar) error

type service struct {
	desc grpc.ServiceDesc
	impl any
}

type collector struct {
	services []service
	seen     map[string]bool
	err      error
}

func (c *collector) RegisterService(d *grpc.ServiceDesc, impl any) {
	if c.err != nil {
		return
	}
	if d == nil || !protoreflect.FullName(d.ServiceName).IsValid() || c.seen[d.ServiceName] || d.ServiceName == healthpb.Health_ServiceDesc.ServiceName ||
		d.HandlerType == nil || impl == nil {
		c.err = ErrRegistration
		return
	}
	ht := reflect.TypeOf(d.HandlerType)
	v := reflect.ValueOf(impl)
	if ht.Kind() != reflect.Pointer || ht.Elem().Kind() != reflect.Interface || !v.Type().Implements(ht.Elem()) {
		c.err = ErrRegistration
		return
	}
	switch v.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Chan, reflect.Func, reflect.Slice:
		if v.IsNil() {
			c.err = ErrRegistration
			return
		}
	}
	names := make(map[string]bool)
	for _, m := range d.Methods {
		if !protoreflect.Name(m.MethodName).IsValid() || names[m.MethodName] || m.Handler == nil {
			c.err = ErrRegistration
			return
		}
		names[m.MethodName] = true
	}
	for _, s := range d.Streams {
		if !protoreflect.Name(s.StreamName).IsValid() || names[s.StreamName] || s.Handler == nil {
			c.err = ErrRegistration
			return
		}
		names[s.StreamName] = true
	}
	copy := *d
	copy.Methods = slices.Clone(d.Methods)
	copy.Streams = slices.Clone(d.Streams)
	c.services = append(c.services, service{copy, impl})
	c.seen[d.ServiceName] = true
}

func collect(register Register, required []string) (out []service, err error) {
	// Generated registration code may panic when UnimplementedServer was
	// embedded as a nil pointer. No grpc.Server exists at this point.
	defer func() {
		if recover() != nil {
			out = nil
			err = ErrRegistration
		}
	}()
	c := &collector{seen: make(map[string]bool)}
	if register != nil {
		if err := register(c); err != nil {
			return nil, err
		}
	}
	if c.err != nil {
		return nil, c.err
	}
	for _, name := range required {
		if !c.seen[name] {
			return nil, ErrRegistration
		}
		delete(c.seen, name)
	}
	return c.services, nil
}
