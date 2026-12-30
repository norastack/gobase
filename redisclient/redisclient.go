// Package redisclient opens and probes a single-node go-redis client.
// The application owns credentials, key naming, retry policy and client shutdown.
package redisclient

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"
)

var ErrConfig = errors.New("redisclient: invalid options or startup timeout")

// Open uses a copy of opts and enables command context deadlines. It preserves
// MaxRetries, including -1 to disable command retries. Supply an explicit address.
// Call Close on success. No client is returned on a failed or canceled probe.
func Open(ctx context.Context, opts *redis.Options, pingTimeout time.Duration) (*redis.Client, error) {
	if ctx == nil || opts == nil || pingTimeout <= 0 || strings.TrimSpace(opts.Addr) == "" ||
		opts.DB < 0 || opts.MaxRetries < -1 || opts.PoolSize < 0 || opts.MinIdleConns < 0 || opts.MaxIdleConns < 0 ||
		opts.MaxActiveConns < 0 || opts.MaxIdleConns > 0 && opts.MinIdleConns > opts.MaxIdleConns ||
		opts.MaxActiveConns > 0 && opts.MinIdleConns > opts.MaxActiveConns ||
		opts.ReadTimeout < 0 || opts.WriteTimeout < 0 || opts.DialTimeout < 0 || opts.PoolTimeout < 0 {
		return nil, ErrConfig
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	probe, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	cfg := *opts
	cfg.ContextTimeoutEnabled = true
	// Automatic endpoint discovery does a synchronous DNS lookup on a
	// separate context. Require explicit endpoint selection when enabled.
	if cfg.MaintNotificationsConfig == nil {
		cfg.MaintNotificationsConfig = &maintnotifications.Config{Mode: maintnotifications.ModeDisabled}
	} else if m := cfg.MaintNotificationsConfig; m.Mode != maintnotifications.ModeDisabled && (m.EndpointType == "" || m.EndpointType == maintnotifications.EndpointTypeAuto) {
		return nil, ErrConfig
	}
	if dial := cfg.Dialer; dial != nil {
		cfg.Dialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := dial(ctx, network, addr)
			if err != nil {
				if c != nil {
					err = errors.Join(err, c.Close())
				}
				return nil, &dialError{err}
			}
			return c, nil
		}
	} else if cfg.Network != "unix" && !strings.HasPrefix(cfg.Addr, "/") {
		if _, _, err := net.SplitHostPort(cfg.Addr); err != nil || strings.ContainsAny(cfg.Addr, "@/") {
			return nil, ErrConfig
		}
	}
	if cfg.TLSConfig != nil {
		cfg.TLSConfig = cfg.TLSConfig.Clone()
	}
	client, err := newClient(&cfg)
	if err != nil {
		return nil, err
	}
	err = client.Ping(probe).Err()
	expired := probe.Err()
	if deadline, ok := probe.Deadline(); expired == nil && ok && !time.Now().Before(deadline) {
		// The socket deadline may fire before the context timer runs.
		expired = context.DeadlineExceeded
	}
	if expired != nil && !errors.Is(err, expired) {
		err = errors.Join(err, expired)
	}
	if err != nil {
		return nil, &probeError{errors.Join(err, client.Close())}
	}
	return client, nil
}

// The SDK releases partially initialized resources if option setup panics.
// Keep this recovery boundary limited to the constructor.
func newClient(opts *redis.Options) (client *redis.Client, err error) {
	defer func() {
		if recover() != nil {
			client = nil
			err = ErrConfig
		}
	}()
	return redis.NewClient(opts), nil
}

type probeError struct{ cause error }

func (*probeError) Error() string   { return "redisclient: startup probe failed" }
func (e *probeError) Unwrap() error { return e.cause }

// The pool logs dial errors directly. Avoid printing custom-dialer diagnostics.
type dialError struct{ cause error }

func (*dialError) Error() string   { return "redisclient: dial failed" }
func (e *dialError) Unwrap() error { return e.cause }
