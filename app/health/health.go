// Package health binds health probe flags and owns a probe server during an
// application lifecycle. Registration is explicit and opens no port.
package health

import (
	"context"
	"errors"
	"time"

	"github.com/norastack/gobase/health"
	"github.com/spf13/pflag"
)

// Component is one registration. Configure it before startup and read Server
// only after Start succeeds. Readiness is controlled by the application.
type Component struct {
	Config health.Config
	server *health.Server
}

// New returns a component listening on a loopback port by default.
func New() *Component {
	return &Component{Config: health.Config{Address: "127.0.0.1:0", Timeout: time.Second}}
}

// AddFlags binds the probe listener settings to a caller-owned group.
func (c *Component) AddFlags(fs *pflag.FlagSet) {
	fs.StringVar(&c.Config.Address, "health.check-address", c.Config.Address, "Health HTTP listen address")
	fs.DurationVar(&c.Config.Timeout, "health.timeout", c.Config.Timeout, "Timeout for a probe batch")
	fs.DurationVar(&c.Config.CacheTTL, "health.cache-ttl", c.Config.CacheTTL, "Cache duration for completed probes (0 disables caching)")
}

func (c *Component) Validate() error        { return c.Config.Validate() }
func (c *Component) Server() *health.Server { return c.server }

func (c *Component) Start(ctx context.Context) error {
	if c.server != nil {
		return errors.New("app/health: already started")
	}
	srv, err := health.New(c.Config)
	if err != nil {
		return err
	}
	if err := srv.Start(ctx); err != nil {
		return errors.Join(err, srv.Stop(ctx))
	}
	c.server = srv
	return nil
}

func (c *Component) Drain() {
	if c.server != nil {
		c.server.Drain()
	}
}

func (c *Component) Stop(ctx context.Context) error {
	if c.server == nil {
		return nil
	}
	return c.server.Stop(ctx)
}
