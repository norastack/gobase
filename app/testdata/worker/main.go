// Command demo-worker shows how a long-lived command owns its resources.
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/norastack/gobase/app"
	"github.com/norastack/gobase/log"
	logflags "github.com/norastack/gobase/log/pflag"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type options struct {
	interval time.Duration
	logging  log.Config
}

func (o *options) AddFlags(fs *pflag.FlagSet) {
	fs.DurationVar(&o.interval, "worker.interval", time.Minute, "interval between jobs")
	logflags.AddFlags(fs, &o.logging)
}

func (o *options) Validate() error {
	if o.interval <= 0 {
		return fmt.Errorf("worker.interval must be positive")
	}
	return o.logging.Validate()
}

func (o *options) run(cmd *cobra.Command, _ []string) error {
	logger, err := log.New(o.logging)
	if err != nil {
		return err
	}
	ticker := time.NewTicker(o.interval)
	defer ticker.Stop()
	logger.Infow("worker started", "interval_ms", o.interval)
	for {
		select {
		case <-cmd.Context().Done():
			logger.Info("worker stopped")
			return logger.Close()
		case <-ticker.C:
			logger.Debug("job completed")
		}
	}
}

func main() {
	opts := &options{logging: log.NewConfig("demo-worker")}
	cmd, err := app.New(app.Config{Use: "demo-worker", Short: "Run a periodic worker", Version: "dev", Options: opts, RunE: opts.run})
	if err == nil {
		err = app.Run(cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
