package app

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

// Keep source values out of the default error text but preserve errors.Is/As.
type inputError struct {
	message string
	cause   error
}

func (e *inputError) Error() string { return e.message }
func (e *inputError) Unwrap() error { return e.cause }

// Callback flags may have side effects. Run them only on explicit CLI input.
func cliOnly(f *pflag.Flag) bool {
	switch f.Value.Type() {
	case "func", "boolfunc":
		return true
	}
	return false
}

var envSeparator = strings.NewReplacer("-", "_", ".", "_", " ", "_")

func envName(key string) string { return strings.ToUpper(envSeparator.Replace(key)) }

func checkFlags(flags *pflag.FlagSet, c Config) error {
	var err error
	flags.VisitAll(func(f *pflag.Flag) {
		if err != nil {
			return
		}
		switch {
		case f.Name == "help" || f.Shorthand == "h",
			c.Version != "" && f.Name == "version",
			!c.NoConfig && (f.Name == "config" || f.Shorthand == "c"):
			err = fmt.Errorf("app: --%s conflicts with a built-in flag", f.Name)
		case f.Name == "" || f.Name != strings.ToLower(f.Name) || strings.HasPrefix(f.Name, ".") || strings.HasSuffix(f.Name, ".") || strings.Contains(f.Name, ".."):
			err = fmt.Errorf("app: expected a lowercase configuration key, got %q", f.Name)
		}
	})
	return err
}

// Source identifies a winning input without exposing its value.
type Source string

const (
	SourceCLI     Source = "flag"
	SourceEnv     Source = "environment"
	SourceFile    Source = "file"
	SourceDefault Source = "default"
)

// Pin the selected file and prefix for the lifetime of a command. The
// contents of the file and the per-key environment are read on each load.
type inputs struct{ path, prefix string }

func resolveInputs(cmd *cobra.Command, c Config) (inputs, error) {
	prefix := c.EnvPrefix
	if prefix == "" {
		prefix = cmd.CommandPath()
	}
	prefix = envName(prefix) + "_"
	var path string
	if !c.NoConfig {
		f := cmd.Flags().Lookup("config")
		var err error
		path, err = configPath(c, cmd.Name(), prefix+"CONFIG", f.Changed, f.Value.String())
		if err != nil {
			return inputs{}, err
		}
	}
	return inputs{path, prefix}, nil
}

func (s *schema) load(in inputs, c Config, tx *transaction) (map[string]Source, error) {
	path, prefix := in.path, in.prefix
	values := make(map[string]any)
	if path != "" {
		root, err := readFile(path)
		if err != nil {
			return nil, &inputError{message: fmt.Sprintf("app: cannot load configuration %q", path), cause: err}
		}
		if err = flatten(root, "", values); err != nil {
			return nil, fmt.Errorf("app: configuration %q: %w", path, err)
		}
	}
	for alias, key := range c.Aliases {
		if v, ok := values[alias]; ok {
			if _, exists := values[key]; exists {
				return nil, fmt.Errorf("app: conflicting keys %q and %q", key, alias)
			}
			values[key] = v
			delete(values, alias)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		if !s.knows(key) {
			return nil, fmt.Errorf("app: unknown configuration key %q", key)
		}
	}
	v := viper.New()
	v.AllowEmptyEnv(true)
	if err := v.MergeConfigMap(values); err != nil {
		return nil, fmt.Errorf("app: merge configuration: %w", err)
	}
	sources := make(map[string]Source)
	for _, k := range s.keys {
		f := s.flags.Lookup(k)
		if f != nil && f.Changed {
			sources[k] = SourceCLI
			continue
		}
		env := prefix + envName(k)
		sources[k] = SourceDefault
		if _, ok := values[k]; ok {
			sources[k] = SourceFile
		}
		if !slices.Contains(c.FileOnly, k) {
			if err := v.BindEnv(k, env); err != nil {
				return nil, err
			}
			if _, ok := os.LookupEnv(env); ok {
				sources[k] = SourceEnv
			}
		}
		raw := v.Get(k)
		if raw == nil {
			continue
		}
		var err error
		if f != nil {
			err = apply(f, raw)
		} else {
			field := s.fields[k]
			value, cause := field.decode(raw)
			if cause == nil {
				tx.undo = append(tx.undo, field.set(s.target, value))
			}
			err = cause
		}
		if err != nil {
			return nil, &inputError{message: fmt.Sprintf("app: invalid %s value for %q", sources[k], k), cause: err}
		}
	}
	return sources, nil
}

// pflag writes directly to caller-owned variables, even on conversion errors.
// Snapshot at registration, before Cobra parses any explicit CLI arguments.
type transaction struct{ undo []func() }

func snapshot(flags *pflag.FlagSet) *transaction {
	tx := &transaction{}
	flags.VisitAll(func(f *pflag.Flag) {
		if cliOnly(f) {
			return
		}
		if sv, ok := f.Value.(pflag.SliceValue); ok {
			saved := slices.Clone(sv.GetSlice())
			tx.undo = append(tx.undo, func() { _ = sv.Replace(saved) })
		} else {
			saved := f.Value.String()
			tx.undo = append(tx.undo, func() {
				if f.Value.String() != saved {
					_ = f.Value.Set(saved)
				}
			})
		}
	})
	return tx
}

func (tx *transaction) rollback() {
	for i := len(tx.undo) - 1; i >= 0; i-- {
		tx.undo[i]()
	}
	tx.undo = nil
}

// Use each flag's own parser for scalar values and CSV. A file array must
// replace defaults without splitting an element that contains a comma.
func apply(f *pflag.Flag, value any) error {
	switch v := value.(type) {
	case []any:
		sv, ok := f.Value.(pflag.SliceValue)
		if !ok {
			return errors.New("expected a scalar")
		}
		items := make([]string, len(v))
		for i, item := range v {
			items[i] = fmt.Sprint(item)
		}
		return sv.Replace(items)
	default:
		return f.Value.Set(fmt.Sprint(value))
	}
}
