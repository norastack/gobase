// Package pflag binds command flags to a gobase logging config. Parsing is
// independent of logger construction, so callers can merge other sources first.
package pflag

import (
	"strconv"
	"time"

	"github.com/norastack/gobase/log"
	"github.com/spf13/pflag"
)

// AddFlags registers log.* flags on a caller-owned FlagSet. When both old and
// new caller or stack flags are given, the last occurrence wins.
func AddFlags(fs *pflag.FlagSet, c *log.Config) {
	fs.StringVar(&c.Service, "log.service", c.Service, "Service name")
	fs.StringVar(&c.Level, "log.level", c.Level, "Minimum level (debug, info, warn, error)")
	fs.StringVar(&c.Format, "log.format", c.Format, "Encoding (json or console)")
	fs.BoolVar(&c.AddCaller, "log.add-caller", c.AddCaller, "Include source file and line")
	fs.BoolVar(&c.EnableColor, "log.enable-color", c.EnableColor, "Colorize console levels")
	fs.StringVar(&c.StacktraceLevel, "log.stacktrace-level", c.StacktraceLevel, "Stack trace threshold (off, debug, info, warn, error)")
	fs.StringSliceVar(&c.OutputPaths, "log.output-paths", c.OutputPaths, "Comma-separated stdout, stderr or files")
	fs.StringSliceVar(&c.HighPriorityOutputPaths, "log.high-priority-output-paths", c.HighPriorityOutputPaths, "Warn and error destinations")
	fs.StringSliceVar(&c.RedactKeys, "log.redact-keys", c.RedactKeys, "Additional sensitive fields")
	// Mark the canonical flag via Set too, so configuration loaders cannot
	// override an explicit legacy switch with an environment or file value.
	fs.BoolFunc("log.disable-caller", "Legacy inverse of log.add-caller", func(raw string) error {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return err
		}
		return fs.Set("log.add-caller", strconv.FormatBool(!v))
	})
	fs.BoolFunc("log.disable-stacktrace", "Legacy stack trace switch", func(raw string) error {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return err
		}
		if v {
			return fs.Set("log.stacktrace-level", "off")
		}
		return fs.Set("log.stacktrace-level", "error")
	})
	if c.Sampling == nil {
		disabled := false
		c.Sampling = &log.SamplingConfig{Enabled: &disabled, Tick: time.Second, Initial: 100, Thereafter: 100}
	} else if c.Sampling.Enabled == nil {
		enabled := true
		c.Sampling.Enabled = &enabled
	}
	s := c.Sampling
	fs.BoolVar(s.Enabled, "log.sampling.enabled", *s.Enabled, "Sample debug and info")
	fs.DurationVar(&s.Tick, "log.sampling.tick", s.Tick, "Sampling interval")
	fs.IntVar(&s.Initial, "log.sampling.initial", s.Initial, "Events kept at start of each interval")
	fs.IntVar(&s.Thereafter, "log.sampling.thereafter", s.Thereafter, "Keep every Nth subsequent event, zero drops all")
}
