// Package logging adapts gobase/log to app.Options and app.Lifecycle.
// Use one instance per command. It does not replace any global logger by default.
package logging

import (
	"context"
	"errors"
	"runtime"

	"github.com/norastack/gobase/log"
	logflags "github.com/norastack/gobase/log/pflag"
	"github.com/spf13/pflag"
)

// Component provides grouped logging flags, validated setup and cleanup.
// Global is intended for single-application binaries using package-level logging.
type Component struct {
	Config log.Config
	Global bool
	// StartupVersion enables a startup event containing only public build data.
	StartupVersion string
	current        *log.Logger
	previous       *log.Logger
}

func New(service string) *Component             { return &Component{Config: log.NewConfig(service)} }
func (c *Component) AddFlags(fs *pflag.FlagSet) { logflags.AddFlags(fs, &c.Config) }
func (c *Component) Validate() error            { return c.Config.Validate() }

// Logger is available after Start until Stop. Drain workers before returning from RunE.
func (c *Component) Logger() *log.Logger { return c.current }
func (c *Component) Start(context.Context) error {
	if c.current != nil {
		return errors.New("app/logging: already started")
	}
	l, err := log.New(c.Config)
	if err != nil {
		return err
	}
	c.current = l
	if c.Global {
		c.previous = log.SetDefault(l)
	}
	if c.StartupVersion != "" {
		l.Infow("application started", "version", c.StartupVersion, "go_version", runtime.Version(), "gomaxprocs", runtime.GOMAXPROCS(0))
	}
	return nil
}

func (c *Component) Stop(context.Context) error {
	if c.current == nil {
		return nil
	}
	if c.previous != nil {
		log.SetDefault(c.previous)
		c.previous = nil
	}
	err := c.current.Close()
	c.current = nil
	return err
}
