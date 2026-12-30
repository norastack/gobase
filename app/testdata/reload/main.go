// Command reload-demo shows hot configuration and graceful HTTP probe shutdown.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/norastack/gobase/app"
	apphealth "github.com/norastack/gobase/app/health"
	"github.com/norastack/gobase/app/logging"
	"github.com/spf13/cobra"
)

type settings struct {
	Address  string
	Accept   bool
	Interval time.Duration
}

func (s *settings) Validate() error {
	if s.Interval <= 0 {
		return errors.New("worker.interval must be positive")
	}
	return nil
}

func run() error {
	logs := logging.New("reload-demo")
	probes := apphealth.New()
	live := &app.Reload[settings]{
		New: func() *settings { return &settings{} },
		Groups: func(s *settings, g *app.NamedFlagSets) {
			g.FlagSet("health").StringVar(&s.Address, "health.check-address", "127.0.0.1:0", "HTTP probe address")
			fs := g.FlagSet("worker")
			fs.BoolVar(&s.Accept, "worker.accept", true, "accept jobs")
			fs.DurationVar(&s.Interval, "worker.interval", time.Second, "poll interval")
		},
		Check: func(old, next *settings) error {
			if next.Address != old.Address {
				return errors.New("listen address requires restart")
			}
			return nil
		},
		OnError: func(error) { logs.Logger().Warn("configuration rejected") },
		OnChange: func(s *settings) {
			logs.Logger().Infow("configuration applied", "accept", s.Accept, "interval_ms", s.Interval)
		},
	}
	probes.Config.Ready = append(probes.Config.Ready, func(context.Context) error {
		if !live.Load().Accept {
			return errors.New("paused")
		}
		return nil
	})
	// Read the validated snapshot before starting the listener. Changing the
	// listener is deliberately rejected, while admission and polling remain live.
	configure := app.Hook{OnStart: func(context.Context) error {
		probes.Config.Address = live.Load().Address
		return nil
	}}
	cmd, err := live.Command(app.Config{
		Use: "reload-demo", Lifecycle: []app.Lifecycle{logs, configure, probes},
		RunE: func(c *cobra.Command, _ []string) error {
			server := probes.Server()
			server.SetReady(true)
			logger := logs.Logger()
			logger.Infow("listening", "addr", server.Addr())
			timer := time.NewTimer(live.Load().Interval)
			defer timer.Stop()
			for {
				select {
				case <-c.Context().Done():
					return nil
				case <-server.Done():
					return server.Err()
				case <-timer.C:
					current := live.Load()
					if current.Accept {
						logger.Debug("poll")
					}
					timer.Reset(current.Interval)
				}
			}
		},
	})
	if err != nil {
		return err
	}
	return app.Run(cmd)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(app.ExitCode(err))
	}
}
