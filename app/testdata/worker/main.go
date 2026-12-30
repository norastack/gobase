// Command demo-worker shows grouped options, signal handling and automatic
// logger cleanup for a long-lived service.
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/norastack/gobase/app"
	"github.com/norastack/gobase/app/logging"
	"github.com/norastack/gobase/version"
	"github.com/spf13/cobra"
)

type options struct {
	interval time.Duration
	logs     *logging.Component
}

func (o *options) Validate() error {
	if o.interval <= 0 {
		return fmt.Errorf("worker.interval must be positive")
	}
	return o.logs.Validate()
}

func run() error {
	logs := logging.New("demo-worker")
	opts := &options{logs: logs}
	cmd, err := app.New(app.Config{
		Use: "demo-worker", Short: "Run a periodic worker", Version: version.Read("").GitVersion,
		Settings: opts,
		Groups: func(g *app.NamedFlagSets) {
			g.FlagSet("worker").DurationVar(&opts.interval, "worker.interval", time.Minute, "interval between jobs")
			logs.AddFlags(g.FlagSet("log"))
		},
		Lifecycle: []app.Lifecycle{logs},
		RunE: func(cmd *cobra.Command, _ []string) error {
			logger := logs.Logger()
			ticker := time.NewTicker(opts.interval)
			defer ticker.Stop()
			logger.Infow("worker started", "interval_ms", opts.interval)
			for {
				select {
				case <-cmd.Context().Done():
					logger.Info("worker stopped")
					return nil
				case <-ticker.C:
					logger.Debug("job completed")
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
