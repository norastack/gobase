// Package grpcgateway assembles generated grpc-gateway routes with explicit
// upstream credentials, connection ownership and safe error conversion.
package grpcgateway

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/norastack/gobase/errorsx/grpcerror"
	"github.com/norastack/gobase/errorsx/httperror"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
)

var (
	ErrConfig     = errors.New("grpcgateway: invalid configuration")
	ErrClosed     = errors.New("grpcgateway: closed")
	ErrNotServing = errors.New("grpcgateway: upstream not serving")
)

// Register is the signature of generated Register<Service>Handler functions.
type Register func(context.Context, *runtime.ServeMux, *grpc.ClientConn) error

// Config either borrows Conn, or creates a connection to Target using exactly
// one of TLS and Plaintext. Dialer customizes networking, not authentication.
// Use an explicit upstream server name and a dedicated client TLS config.
type Config struct {
	Conn           *grpc.ClientConn
	Target         string
	TLS            *tls.Config
	Plaintext      bool
	Dialer         func(context.Context, string) (net.Conn, error)
	UseEnumNumbers bool
	GRPCErrors     grpcerror.Mapper
	HTTPErrors     httperror.Mapper
}

// Gateway serves the registered routes. Call Close after draining HTTP.
type Gateway struct {
	mux    *runtime.ServeMux
	conn   *grpc.ClientConn
	owned  bool
	closed atomic.Bool
	once   sync.Once
	err    error
}

// New registers all handlers before publication. NewClient is lazy. Call
// Check separately with a bounded context if startup depends on the upstream.
func New(ctx context.Context, c Config, registrations ...Register) (*Gateway, error) {
	return NewWithMetadata(ctx, c, Metadata{}, registrations...)
}

// Metadata lists approved textual upstream response metadata keys. Lists
// are independent and empty by default. Runtime HTTP prefixes are retained.
type Metadata struct {
	Headers, Trailers []string
}

var metadataKey = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

func matcher(keys []string, prefix string) (runtime.HeaderMatcherFunc, error) {
	allowed := make(map[string]bool, len(keys))
	for _, key := range keys {
		if !metadataKey.MatchString(key) || strings.HasSuffix(strings.ToLower(key), "-bin") {
			return nil, ErrConfig
		}
		allowed[strings.ToLower(key)] = true
	}
	return func(key string) (string, bool) {
		return prefix + key, allowed[strings.ToLower(key)]
	}, nil
}

// NewWithMetadata works like New and snapshots response metadata allowlists.
func NewWithMetadata(ctx context.Context, c Config, metadata Metadata, registrations ...Register) (*Gateway, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(registrations) == 0 {
		return nil, ErrConfig
	}
	for _, register := range registrations {
		if register == nil {
			return nil, ErrConfig
		}
	}
	headers, err := matcher(metadata.Headers, runtime.MetadataHeaderPrefix)
	if err != nil {
		return nil, err
	}
	trailers, err := matcher(metadata.Trailers, runtime.MetadataTrailerPrefix)
	if err != nil {
		return nil, err
	}
	g := &Gateway{conn: c.Conn, owned: c.Conn == nil}
	if c.Conn != nil {
		if c.TLS != nil || c.Plaintext || c.Target != "" || c.Dialer != nil {
			return nil, ErrConfig
		}
	} else {
		if strings.TrimSpace(c.Target) == "" || (c.TLS != nil) == c.Plaintext {
			return nil, ErrConfig
		}
		var creds credentials.TransportCredentials
		if c.Plaintext {
			creds = insecure.NewCredentials()
		} else {
			if c.TLS.InsecureSkipVerify || strings.TrimSpace(c.TLS.ServerName) == "" {
				return nil, ErrConfig
			}
			creds = credentials.NewTLS(c.TLS.Clone())
		}
		opts := []grpc.DialOption{grpc.WithTransportCredentials(creds)}
		if c.Dialer != nil {
			opts = append(opts, grpc.WithContextDialer(c.Dialer))
		}
		conn, err := grpc.NewClient(c.Target, opts...)
		if err != nil {
			return nil, err
		}
		g.conn = conn
	}
	g.mux = runtime.NewServeMux(
		runtime.WithOutgoingHeaderMatcher(headers),
		runtime.WithOutgoingTrailerMatcher(trailers),
		runtime.WithMarshalerOption(runtime.MIMEWildcard, &runtime.JSONPb{MarshalOptions: protojson.MarshalOptions{UseEnumNumbers: c.UseEnumNumbers, EmitUnpopulated: true}}),
		runtime.WithErrorHandler(func(_ context.Context, _ *runtime.ServeMux, _ runtime.Marshaler, w http.ResponseWriter, _ *http.Request, err error) {
			_ = c.HTTPErrors.Write(w, c.GRPCErrors.Decode(err))
		}),
		runtime.WithStreamErrorHandler(func(ctx context.Context, err error) *status.Status {
			decoded := c.GRPCErrors.Decode(err)
			if code, ok := ctx.Value(streamCodeKey{}).(*int); ok {
				*code = c.HTTPErrors.Map(decoded).Status
			}
			return status.Convert(c.GRPCErrors.Encode(decoded))
		}),
		runtime.WithRoutingErrorHandler(func(_ context.Context, _ *runtime.ServeMux, _ runtime.Marshaler, w http.ResponseWriter, _ *http.Request, code int) {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, http.StatusText(code), code)
		}),
	)
	for _, register := range registrations {
		if err := register(ctx, g.mux, g.conn); err != nil {
			return nil, errors.Join(err, g.Close())
		}
		if err := ctx.Err(); err != nil {
			return nil, errors.Join(err, g.Close())
		}
	}
	return g, nil
}

// grpc-gateway chooses its own HTTP code after invoking the stream error
// handler, and only calls WriteHeader for an error before the first frame.
// Carry the HTTP mapper's code through that call without buffering frames.
type streamCodeKey struct{}

type streamWriter struct {
	http.ResponseWriter
	code      int
	committed bool
}

func (w *streamWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *streamWriter) WriteHeader(code int) {
	w.committed = true
	if w.code != 0 {
		code = w.code
		w.Header().Set("Cache-Control", "no-store")
	}
	w.ResponseWriter.WriteHeader(code)
}

// The stream may end in an error after successful frames, or reach EOF
// without writing any frames. Apply the cache policy before either commit.
func (w *streamWriter) streamCache() {
	if !w.committed && w.Header().Get("Transfer-Encoding") == "chunked" {
		w.Header().Set("Cache-Control", "no-store")
	}
}

func (w *streamWriter) Write(data []byte) (int, error) {
	w.streamCache()
	w.committed = true
	return w.ResponseWriter.Write(data)
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if g.closed.Load() {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	out := &streamWriter{ResponseWriter: w}
	g.mux.ServeHTTP(out, r.WithContext(context.WithValue(r.Context(), streamCodeKey{}, &out.code)))
	out.streamCache()
}

// Check calls the standard gRPC health service for the requested name.
func (g *Gateway) Check(ctx context.Context, service string) error {
	if g.closed.Load() {
		return ErrClosed
	}
	v, err := healthpb.NewHealthClient(g.conn).Check(ctx, &healthpb.HealthCheckRequest{Service: service})
	if err != nil {
		return err
	}
	if v.Status != healthpb.HealthCheckResponse_SERVING {
		return ErrNotServing
	}
	return nil
}

// Close rejects new HTTP work and closes only internally created connections.
func (g *Gateway) Close() error {
	g.once.Do(func() {
		g.closed.Store(true)
		if g.owned {
			g.err = g.conn.Close()
		}
	})
	return g.err
}
