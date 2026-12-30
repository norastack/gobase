// Package etcdclient connects to etcd v3 and provides an optional lease-backed
// Kratos registrar. It does not share storage namespaces or close borrowed clients.
package etcdclient

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
	"go.uber.org/zap"
)

var (
	ErrConfig  = errors.New("etcdclient: invalid configuration")
	ErrConnect = errors.New("etcdclient: connect failed")
	ErrProbe   = errors.New("etcdclient: status probe failed")
	ErrClose   = errors.New("etcdclient: cleanup failed")
)

// Config accepts explicit host:port endpoints. URL schemes, when present,
// must agree with TLS. Username and password require TLS.
type Config struct {
	Endpoints []string
	Timeout   time.Duration
	Username  string      `json:"-"`
	Password  string      `json:"-"`
	TLS       *tls.Config `json:"-"`
}

func (Config) String() string   { return "etcdclient.Config{redacted}" }
func (Config) GoString() string { return "etcdclient.Config{redacted}" }

func (c Config) validate() error {
	if len(c.Endpoints) == 0 || c.Timeout <= 0 || (c.Username == "") != (c.Password == "") || c.Username != "" && c.TLS == nil ||
		c.TLS != nil && (c.TLS.InsecureSkipVerify || c.TLS.MinVersion != 0 && c.TLS.MinVersion < tls.VersionTLS12) {
		return ErrConfig
	}
	for _, endpoint := range c.Endpoints {
		if scheme, addr, ok := strings.Cut(endpoint, "://"); ok {
			if scheme != "https" && scheme != "http" || (scheme == "https") != (c.TLS != nil) {
				return ErrConfig
			}
			endpoint = addr
		}
		h, p, err := net.SplitHostPort(endpoint)
		port, e := strconv.ParseUint(p, 10, 16)
		if err != nil || e != nil || h == "" || port == 0 || strings.ContainsAny(h, "/@?# \n\r\t") {
			return ErrConfig
		}
	}
	return nil
}

// Open probes at least one member under the startup budget. The returned
// client survives cancellation of ctx and must be closed by the caller.
func Open(ctx context.Context, c Config) (*clientv3.Client, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	start, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	run, abort := context.WithCancel(context.WithoutCancel(ctx))
	detach := context.AfterFunc(start, abort)
	opts := clientv3.Config{Context: run, Endpoints: slices.Clone(c.Endpoints), Username: c.Username, Password: c.Password, DialTimeout: c.Timeout, Logger: zap.NewNop()}
	if c.TLS != nil {
		opts.TLS = c.TLS.Clone()
	}
	client, err := clientv3.New(opts)
	if err != nil {
		detach()
		abort()
		return nil, errors.Join(ErrConnect, start.Err())
	}
	// Close of the client cancels its derived context. Also release the
	// parent cancellation handle after the client lifetime ends.
	context.AfterFunc(client.Ctx(), abort)
	for i, endpoint := range opts.Endpoints {
		until, _ := start.Deadline()
		probe, stop := context.WithTimeout(start, time.Until(until)/time.Duration(len(opts.Endpoints)-i))
		_, err = client.Status(probe, endpoint)
		stop()
		if err == nil && start.Err() == nil && detach() {
			return client, nil
		}
		if start.Err() != nil {
			break
		}
	}
	detach()
	abort()
	var cleanup error
	if client.Close() != nil {
		cleanup = ErrClose
	}
	return nil, errors.Join(ErrProbe, start.Err(), cleanup)
}
