// Package consulclient connects to an explicitly configured Consul agent,
// probes the leader and optionally registers a TTL-backed Kratos instance.
package consulclient

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/hashicorp/consul/api"
)

var (
	ErrConfig = errors.New("consulclient: invalid configuration")
	ErrProbe  = errors.New("consulclient: leader probe failed")
	ErrClosed = errors.New("consulclient: closed")
)

// Config uses a literal host:port address and an explicit http or https
// scheme. A supplied ACL token requires HTTPS. Namespace and Partition
// override the corresponding environment settings. Implicit scopes fail
// validation before any request is sent.
type Config struct {
	Address, Scheme      string
	Timeout              time.Duration
	Token                string      `json:"-"`
	TLS                  *tls.Config `json:"-"`
	Namespace, Partition string
}

func (Config) String() string   { return "consulclient.Config{redacted}" }
func (Config) GoString() string { return "consulclient.Config{redacted}" }

func (c Config) valid() bool {
	h, p, err := net.SplitHostPort(c.Address)
	port, e := strconv.ParseUint(p, 10, 16)
	if err != nil || e != nil || h == "" || port == 0 || strings.ContainsAny(h, "/@?# \r\n\t") {
		return false
	}
	if c.Scheme != "https" && c.Scheme != "http" || c.Timeout <= 0 || c.Scheme != "https" && (c.Token != "" || c.TLS != nil) {
		return false
	}
	if c.TLS != nil && (c.TLS.InsecureSkipVerify || c.TLS.MinVersion != 0 && c.TLS.MinVersion < tls.VersionTLS12) {
		return false
	}
	// The SDK falls back to these credentials even with an explicit address.
	return os.Getenv(api.HTTPTokenFileEnvName) == "" && (os.Getenv(api.HTTPTokenEnvName) == "" || c.Token != "")
}

type transport struct {
	http   *http.Transport
	closed atomic.Bool
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.closed.Load() {
		return nil, ErrClosed
	}
	return t.http.RoundTrip(req)
}

// Client owns a private connection pool. Close after stopping all registrars.
type Client struct {
	*api.Client
	transport *transport
}

// Open probes the current leader with a bounded request. HTTP redirects and
// environment proxies are disabled. The returned client owns its transport.
func Open(ctx context.Context, c Config) (*Client, error) {
	if !c.valid() {
		return nil, ErrConfig
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	httpTransport := &http.Transport{DialContext: (&net.Dialer{Timeout: c.Timeout}).DialContext, TLSHandshakeTimeout: c.Timeout, IdleConnTimeout: 90 * time.Second}
	if c.TLS != nil {
		httpTransport.TLSClientConfig = c.TLS.Clone()
	}
	t := &transport{http: httpTransport}
	httpClient := &http.Client{Timeout: c.Timeout, Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	cfg := &api.Config{
		Address: c.Address, Scheme: c.Scheme, Token: c.Token, Transport: httpTransport, HttpClient: httpClient,
		Namespace: c.Namespace, Partition: c.Partition,
	}
	raw, err := api.NewClient(cfg)
	// NewClient fills empty fields from the process environment. Check the
	// actual SDK configuration before sending even the leader probe.
	if err != nil || cfg.Namespace != c.Namespace || cfg.Partition != c.Partition || cfg.Token != c.Token || cfg.TokenFile != "" {
		httpTransport.CloseIdleConnections()
		return nil, ErrConfig
	}
	client := &Client{raw, t}
	leader, err := raw.Status().LeaderWithQueryOptions((&api.QueryOptions{}).WithContext(ctx))
	if err != nil || leader == "" || ctx.Err() != nil {
		_ = client.Close()
		return nil, errors.Join(ErrProbe, ctx.Err())
	}
	return client, nil
}

// Close rejects future requests and retires idle connections. Active calls
// remain governed by their own contexts and the configured request timeout.
func (c *Client) Close() error {
	if !c.transport.closed.Swap(true) {
		c.transport.http.CloseIdleConnections()
	}
	return nil
}
