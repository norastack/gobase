// Package log builds concurrency-safe Zap loggers for Go services.
// New creates an independent logger. Init installs a process default.
package log

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap/zapcore"
)

// Config is copied by New. Writers, extractors and hooks must be concurrency-safe
// if shared across independent loggers.
type Config struct {
	Service           string          `json:"service" mapstructure:"service"`
	Level             string          `json:"level,omitempty" mapstructure:"level"`
	Format            string          `json:"format,omitempty" mapstructure:"format"`
	ResolveLogValuers bool            `json:"resolve_log_valuers,omitempty" mapstructure:"resolve-log-valuers"`
	AddCaller         bool            `json:"add_caller,omitempty" mapstructure:"add-caller"`
	EnableColor       bool            `json:"enable_color,omitempty" mapstructure:"enable-color"`
	StacktraceLevel   string          `json:"stacktrace_level,omitempty" mapstructure:"stacktrace-level"`
	Sampling          *SamplingConfig `json:"sampling,omitempty" mapstructure:"sampling"`
	RedactKeys        []string        `json:"redact_keys,omitempty" mapstructure:"redact-keys"`

	// Use stdout, stderr or local file names. Only files opened by New are closed.
	OutputPaths             []string `json:"output_paths,omitempty" mapstructure:"output-paths"`
	HighPriorityOutputPaths []string `json:"high_priority_output_paths,omitempty" mapstructure:"high-priority-output-paths"`
	// By default, debug/info go to stdout and warn/error go to stderr.
	// Setting only the normal route sends all levels there.
	Output             io.Writer `json:"-" mapstructure:"-"`
	HighPriorityOutput io.Writer `json:"-" mapstructure:"-"`

	// ContextFields reserves keys for WithContext. Empty values are omitted.
	ContextFields map[string]func(context.Context) string `json:"-" mapstructure:"-"`
	// Mirror receives the same filtered, sampled events. Its backend lifecycle
	// belongs to the caller (for example an OpenTelemetry LoggerProvider).
	Mirror zapcore.Core `json:"-" mapstructure:"-"`

	// Hooks run synchronously for each accepted event, after filtering and sampling.
	// Do not log back into the same instance from a hook.
	Hooks []func(zapcore.Entry) error `json:"-" mapstructure:"-"`
}

// NewConfig returns the defaults for a service. Sampling and stacks are off.
func NewConfig(service string) Config {
	return Config{Service: service, Level: "info", Format: "json"}
}

func (c Config) clone() Config {
	c.OutputPaths = slices.Clone(c.OutputPaths)
	c.HighPriorityOutputPaths = slices.Clone(c.HighPriorityOutputPaths)
	c.RedactKeys = slices.Clone(c.RedactKeys)
	c.ContextFields = maps.Clone(c.ContextFields)
	c.Hooks = slices.Clone(c.Hooks)
	if c.Sampling != nil {
		s := *c.Sampling
		if s.Enabled != nil {
			enabled := *s.Enabled
			s.Enabled = &enabled
		}
		c.Sampling = &s
	}
	return c
}

// SamplingConfig applies per level and message to debug and info only.
// Nil Sampling or explicit enabled=false disables it. Zero Thereafter drops
// all entries after the initial burst.
type SamplingConfig struct {
	Enabled    *bool         `json:"enabled,omitempty" mapstructure:"enabled"`
	Tick       time.Duration `json:"tick" mapstructure:"tick"`
	Initial    int           `json:"initial" mapstructure:"initial"`
	Thereafter int           `json:"thereafter" mapstructure:"thereafter"`
}

func (s *SamplingConfig) active() bool {
	return s != nil && (s.Enabled == nil || *s.Enabled)
}

// DecodeConfig reads one strict JSON configuration and validates it without
// opening any files. Use json.Unmarshal into a Config to overlay defaults.
func DecodeConfig(r io.Reader) (Config, error) {
	var c Config
	dec := json.NewDecoder(r)
	if err := dec.Decode(&c); err != nil {
		return Config{}, err
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return Config{}, fmt.Errorf("log: unexpected trailing JSON")
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// JSON's default struct decoding silently accepts repeated and case-insensitive
// keys. Reject those too, including inside custom unmarshalers.
func decodeObject(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	start, err := dec.Token()
	if err != nil {
		return err
	}
	if start != json.Delim('{') {
		return fmt.Errorf("log: expected a JSON object")
	}
	seen := make(map[string]bool)
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return err
		}
		key := token.(string)
		if key != strings.ToLower(key) || seen[key] {
			return fmt.Errorf("log: invalid or duplicate option %q", key)
		}
		seen[key] = true
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return err
		}
		if string(v) == "null" && key != "sampling" {
			return fmt.Errorf("log: null option %q", key)
		}
	}
	strict := json.NewDecoder(bytes.NewReader(data))
	strict.DisallowUnknownFields()
	return strict.Decode(dst)
}

// UnmarshalJSON updates c only after the complete object has decoded.
func (c *Config) UnmarshalJSON(data []byte) error {
	type plain Config
	next := plain(c.clone())
	if err := decodeObject(data, &next); err != nil {
		return fmt.Errorf("log config: %w", err)
	}
	*c = Config(next)
	return nil
}

// UnmarshalJSON accepts a Go duration string or nanoseconds.
func (s *SamplingConfig) UnmarshalJSON(data []byte) error {
	type plain SamplingConfig
	next := plain(*s)
	if s.Enabled != nil {
		enabled := *s.Enabled
		next.Enabled = &enabled
	}
	v := struct {
		*plain
		Tick json.RawMessage `json:"tick"`
	}{plain: &next}
	if err := decodeObject(data, &v); err != nil {
		return fmt.Errorf("sampling: %w", err)
	}
	if len(v.Tick) > 0 {
		if v.Tick[0] == '"' {
			var raw string
			if err := json.Unmarshal(v.Tick, &raw); err != nil {
				return err
			}
			d, err := time.ParseDuration(raw)
			if err != nil {
				return fmt.Errorf("log: sampling tick: %w", err)
			}
			next.Tick = d
		} else if err := json.Unmarshal(v.Tick, &next.Tick); err != nil {
			return err
		}
	}
	*s = SamplingConfig(next)
	return nil
}

func parseLevel(s string) (zapcore.Level, error) {
	switch strings.ToLower(s) {
	case "debug":
		return zapcore.DebugLevel, nil
	case "info":
		return zapcore.InfoLevel, nil
	case "warn":
		return zapcore.WarnLevel, nil
	case "error":
		return zapcore.ErrorLevel, nil
	default:
		return 0, fmt.Errorf("log: invalid level %q", s)
	}
}

// Validate checks the configuration without opening files or changing defaults.
func (c Config) Validate() error {
	if strings.TrimSpace(c.Service) == "" {
		return fmt.Errorf("log: service is required")
	}
	if c.Level != "" {
		if _, err := parseLevel(c.Level); err != nil {
			return err
		}
	}
	if c.StacktraceLevel != "" && c.StacktraceLevel != "off" {
		if _, err := parseLevel(c.StacktraceLevel); err != nil {
			return fmt.Errorf("log: stacktrace: %w", err)
		}
	}
	if c.Output != nil && len(c.OutputPaths) > 0 || c.HighPriorityOutput != nil && len(c.HighPriorityOutputPaths) > 0 {
		return fmt.Errorf("log: choose a writer or paths per route")
	}
	for _, paths := range [][]string{c.OutputPaths, c.HighPriorityOutputPaths} {
		seen := make(map[string]bool)
		for _, p := range paths {
			if strings.TrimSpace(p) == "" || seen[p] {
				return fmt.Errorf("log: blank or repeated output path %q", p)
			}
			seen[p] = true
		}
	}
	for _, w := range []any{c.Output, c.HighPriorityOutput, c.Mirror} {
		switch v := reflect.ValueOf(w); v.Kind() {
		case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
			if v.IsNil() {
				return fmt.Errorf("log: nil output of type %T", w)
			}
		}
	}
	if c.Format != "" && c.Format != "json" && c.Format != "console" {
		return fmt.Errorf("log: invalid format %q", c.Format)
	}
	if c.EnableColor && c.Format != "console" {
		return fmt.Errorf("log: color requires console format")
	}
	if s := c.Sampling; s.active() && (s.Tick <= 0 || s.Initial <= 0 || s.Thereafter < 0) {
		return fmt.Errorf("log: sampling requires tick > 0, initial > 0 and thereafter >= 0")
	}
	for k, extract := range c.ContextFields {
		if !validKey(k) || reserved(k) || extract == nil {
			return fmt.Errorf("log: invalid context field %q", k)
		}
	}
	for _, key := range c.RedactKeys {
		if !validKey(key) || reserved(key) {
			return fmt.Errorf("log: invalid redaction key %q", key)
		}
	}
	for _, h := range c.Hooks {
		if h == nil {
			return fmt.Errorf("log: nil hook")
		}
	}
	return nil
}
