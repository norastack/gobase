package app

import (
	"errors"
	"fmt"
	"os"
	"sort"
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
	names := map[string]string{}
	if !c.NoConfig {
		names["CONFIG"] = "config"
	}
	var err error
	flags.VisitAll(func(f *pflag.Flag) {
		if err != nil {
			return
		}
		key := envName(f.Name)
		switch {
		case f.Name == "help" || f.Shorthand == "h",
			c.Version != "" && f.Name == "version",
			!c.NoConfig && (f.Name == "config" || f.Shorthand == "c"):
			err = fmt.Errorf("app: --%s conflicts with a built-in flag", f.Name)
		case names[key] != "":
			err = fmt.Errorf("app: --%s and --%s map to the same environment variable", names[key], f.Name)
		case f.Name == "" || f.Name != strings.ToLower(f.Name) || strings.HasPrefix(f.Name, ".") || strings.HasSuffix(f.Name, ".") || strings.Contains(f.Name, ".."):
			err = fmt.Errorf("app: expected a lowercase configuration key, got %q", f.Name)
		}
		for i := range f.Name {
			if f.Name[i] == '.' && flags.Lookup(f.Name[:i]) != nil {
				err = fmt.Errorf("app: --%s cannot be both a value and a section", f.Name[:i])
				return
			}
		}
		names[key] = f.Name
	})
	return err
}

func load(cmd *cobra.Command, flags *pflag.FlagSet, c Config) error {
	prefix := c.EnvPrefix
	if prefix == "" {
		prefix = cmd.CommandPath()
	}
	prefix = envName(prefix) + "_"
	v := viper.New()
	if !c.NoConfig {
		path := c.ConfigFile
		if f := cmd.Flags().Lookup("config"); f.Changed {
			path = f.Value.String()
			if path == "" {
				return errors.New("app: --config requires a nonempty path")
			}
		} else if val, ok := os.LookupEnv(prefix + "CONFIG"); ok {
			path = val
		}
		if path != "" {
			v.SetConfigFile(path)
			if err := v.ReadInConfig(); err != nil {
				return &inputError{message: fmt.Sprintf("app: cannot load configuration %q", path), cause: err}
			}
			keys := v.AllKeys()
			sort.Strings(keys)
			for _, k := range keys {
				if f := flags.Lookup(k); f == nil || cliOnly(f) {
					return fmt.Errorf("app: unknown configuration key %q", k)
				}
				if v.Get(k) == nil {
					return fmt.Errorf("app: null value for %q", k)
				}
			}
		}
	}
	// A pflag already parsed its explicit CLI value. Never stringify and
	// parse it again, especially repeated slices, zero values and custom types.
	v.AllowEmptyEnv(true)
	var err error
	flags.VisitAll(func(f *pflag.Flag) {
		if err != nil || f.Changed || cliOnly(f) {
			return
		}
		name := prefix + envName(f.Name)
		if err = v.BindEnv(f.Name, name); err != nil {
			return
		}
		value := v.Get(f.Name)
		if value == nil {
			return
		}
		if cause := apply(f, value); cause != nil {
			source := "configuration file"
			if _, ok := os.LookupEnv(name); ok {
				source = name
			}
			err = &inputError{message: fmt.Sprintf("app: invalid %s value for --%s", source, f.Name), cause: cause}
		}
	})
	return err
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
			switch item.(type) {
			case nil, []any, map[string]any:
				return errors.New("expected a list of scalars")
			}
			items[i] = fmt.Sprint(item)
		}
		return sv.Replace(items)
	case map[string]any:
		return errors.New("expected a scalar or list")
	default:
		return f.Value.Set(fmt.Sprint(value))
	}
}
