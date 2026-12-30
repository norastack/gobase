// Package app builds Cobra commands with isolated pflag options and Viper
// configuration. A command and its options are for a single execution.
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"reflect"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Options registers the keys accepted from flags, environment and files.
// If implemented, Complete() error and Validate() error are called in order
// after all values are available and before RunE.
type Options interface {
	AddFlags(*pflag.FlagSet)
}

// FlagsFunc adapts an inline flag registration function to Options.
type FlagsFunc func(*pflag.FlagSet)

func (f FlagsFunc) AddFlags(fs *pflag.FlagSet) {
	if f != nil {
		f(fs)
	}
}

// Config describes a runnable command. Use the returned *cobra.Command to
// customize help, I/O, completion and the rest of the command tree.
type Config struct {
	Use     string
	Short   string
	Long    string
	Version string
	Args    cobra.PositionalArgs // Defaults to cobra.NoArgs.
	Options Options
	RunE    func(*cobra.Command, []string) error

	// EnvPrefix defaults to the command path, including parent names.
	EnvPrefix string
	// ConfigFile is the default file, overridden by PREFIX_CONFIG or -c.
	// With no file specified the application does not search the filesystem.
	ConfigFile string
	// NoConfig disables file loading and -c/--config. Environment still works.
	NoConfig bool
}

// New creates a runnable command without changing process-wide state.
// Register application settings through Options, not the returned command's
// extra flags. Additional Cobra flags remain CLI-only.
func New(c Config) (*cobra.Command, error) {
	c.Use = strings.TrimSpace(c.Use)
	if c.Use == "" {
		return nil, errors.New("app: command name is required")
	}
	if c.RunE == nil {
		return nil, errors.New("app: RunE is required")
	}
	if c.NoConfig && c.ConfigFile != "" {
		return nil, errors.New("app: ConfigFile conflicts with NoConfig")
	}
	if c.Args == nil {
		c.Args = cobra.NoArgs
	}
	cmd := &cobra.Command{
		Use: c.Use, Short: c.Short, Long: c.Long, Version: c.Version, Args: c.Args,
		SilenceUsage: true, SilenceErrors: true,
	}
	flags := pflag.NewFlagSet(cmd.Name(), pflag.ContinueOnError)
	if c.Options != nil {
		if v := reflect.ValueOf(c.Options); v.Kind() == reflect.Pointer && v.IsNil() {
			return nil, errors.New("app: nil options pointer")
		}
		c.Options.AddFlags(flags)
	}
	if err := checkFlags(flags, c); err != nil {
		return nil, err
	}
	cmd.Flags().AddFlagSet(flags)
	if !c.NoConfig {
		cmd.Flags().StringP("config", "c", c.ConfigFile, "Configuration file (YAML, JSON or TOML)")
	}
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		// pflag's invalid-value errors include the original command line value.
		var invalid *pflag.InvalidValueError
		if errors.As(err, &invalid) {
			return &inputError{message: "app: invalid value for --" + invalid.GetFlag().Name, cause: err}
		}
		return err
	})
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := load(cmd, flags, c); err != nil {
			return err
		}
		if o, ok := c.Options.(interface{ Complete() error }); ok {
			if err := o.Complete(); err != nil {
				return fmt.Errorf("app: complete options: %w", err)
			}
		}
		if o, ok := c.Options.(interface{ Validate() error }); ok {
			if err := o.Validate(); err != nil {
				return fmt.Errorf("app: validate options: %w", err)
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return c.RunE(cmd, args)
	}
	return cmd, nil
}

// Run executes cmd with cancellation on interrupt or SIGTERM. It returns the
// execution error to main without exiting or closing caller resources.
// Embedded callers can instead use cmd.ExecuteContext directly.
func Run(cmd *cobra.Command) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return cmd.ExecuteContext(ctx)
}
