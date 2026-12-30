// Package otlpgrpc builds OTLP trace exporter factories without registering
// process-wide OpenTelemetry components.
package otlpgrpc

import (
	"context"
	"crypto/tls"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	driver "go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/norastack/gobase/telemetry"
)

// Config takes a host:port endpoint and a positive per-batch timeout.
// TLS is required unless Insecure is explicitly enabled.
type Config struct {
	Endpoint string
	Timeout  time.Duration
	Insecure bool
}

var label = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func valid(endpoint string) bool {
	host, port, err := net.SplitHostPort(endpoint)
	if err != nil || len(host) == 0 || len(host) > 253 {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 || net.JoinHostPort(host, strconv.FormatUint(n, 10)) != endpoint {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	for _, part := range strings.Split(host, ".") {
		if !label.MatchString(part) {
			return false
		}
	}
	return true
}

// New validates the destination without dialing. The factory creates an
// owned exporter. Successful startup alone does not establish connectivity.
func New(cfg Config) (telemetry.Factory, error) {
	if cfg.Timeout <= 0 || !valid(cfg.Endpoint) {
		return nil, telemetry.ErrConfig
	}
	return func(ctx context.Context) (sdk.SpanExporter, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		opts := []driver.Option{driver.WithEndpoint(cfg.Endpoint), driver.WithTimeout(cfg.Timeout), driver.WithHeaders(nil)}
		if cfg.Insecure {
			// The driver prioritizes credentials loaded from the environment
			// over WithInsecure. Explicit credentials override both.
			opts = append(opts, driver.WithTLSCredentials(insecure.NewCredentials()))
		} else {
			opts = append(opts, driver.WithTLSCredentials(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})))
		}
		return driver.New(ctx, opts...)
	}, nil
}
