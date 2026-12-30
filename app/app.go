// Package app builds Cobra commands with isolated pflag options and Viper
// configuration. A command and its options are for a single execution.
package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/signal"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/norastack/gobase/version"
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
	// BuildInfo optionally supplies release metadata, including a build date.
	BuildInfo *version.Info
	Args      cobra.PositionalArgs // Defaults to cobra.NoArgs.
	Options   Options
	// Groups adds named sets without importing Kubernetes.
	Groups func(*NamedFlagSets)
	// PersistentFlags are explicit CLI-only flags inherited by child commands.
	PersistentFlags Options
	// Settings is a pointer to a struct with mapstructure tags. By default
	// the tagged fields of Options are considered. With no Options, Settings
	// can also implement Complete and Validate for grouped flags.
	Settings any
	// Aliases maps legacy file keys to canonical registered names.
	Aliases map[string]string
	// FileOnly prevents environment binding for tagged settings.
	FileOnly []string
	// SensitiveFlags hides additional default values in help.
	SensitiveFlags []string
	// SearchPaths are opt-in fallback directories in priority order.
	SearchPaths []string
	// ReportSources receives only key names and source categories after validation.
	ReportSources func(map[string]Source)
	// Lifecycle starts in order and stops in reverse, sharing one deadline.
	Lifecycle       []Lifecycle
	ShutdownTimeout time.Duration
	// BeforeRun sees merged, validated options and initialized components.
	BeforeRun func(*cobra.Command, []string) error
	RunE      func(*cobra.Command, []string) error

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
	return newCommand(c, nil)
}

func newCommand(c Config, watch *watchPlan) (*cobra.Command, error) {
	c.Use = strings.TrimSpace(c.Use)
	if c.Use == "" {
		return nil, errors.New("app: command name is required")
	}
	if c.RunE == nil {
		return nil, errors.New("app: RunE is required")
	}
	if c.NoConfig && (c.ConfigFile != "" || len(c.SearchPaths) > 0) {
		return nil, errors.New("app: configuration files disabled")
	}
	if c.ShutdownTimeout < 0 {
		return nil, errors.New("app: negative shutdown timeout")
	}
	if c.ShutdownTimeout == 0 {
		c.ShutdownTimeout = defaultShutdownTimeout
	}
	c.Lifecycle = slices.Clone(c.Lifecycle)
	c.SearchPaths = slices.Clone(c.SearchPaths)
	c.FileOnly = slices.Clone(c.FileOnly)
	c.Aliases = maps.Clone(c.Aliases)
	for _, v := range []any{c.Options, c.PersistentFlags} {
		if isNilPointer(v) {
			return nil, errors.New("app: nil options pointer")
		}
	}
	for _, l := range c.Lifecycle {
		if l == nil || isNilPointer(l) {
			return nil, errors.New("app: nil lifecycle component")
		}
	}
	if c.Args == nil {
		c.Args = cobra.NoArgs
	}
	info := version.Info{}
	if c.Version != "" {
		info = version.Read(c.Version)
	}
	if c.BuildInfo != nil {
		info = *c.BuildInfo
		if c.Version == "" {
			c.Version = info.GitVersion
		} else {
			info.GitVersion = c.Version
		}
	}
	cmd := &cobra.Command{
		Use: c.Use, Short: c.Short, Long: c.Long, Version: c.Version,
		SilenceUsage: true, SilenceErrors: true,
	}
	flags, err := setupFlags(cmd, c)
	if err != nil {
		return nil, err
	}
	schema, err := newSchema(c, flags)
	if err != nil {
		return nil, err
	}
	installVersion(cmd, info)
	tx := snapshot(flags)
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if err := c.Args(cmd, args); err != nil {
			tx.rollback()
			return &UsageError{err}
		}
		return nil
	}
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		tx.rollback()
		var invalid *pflag.InvalidValueError
		if errors.As(err, &invalid) {
			err = &inputError{message: "app: invalid value for --" + invalid.GetFlag().Name, cause: err}
		}
		return &UsageError{err}
	})
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		if err := ctx.Err(); err != nil {
			tx.rollback()
			return err
		}
		in, err := resolveInputs(cmd, c)
		if err != nil {
			tx.rollback()
			return &UsageError{err}
		}
		run := c
		if watch != nil {
			// Subscribe before the first read so that an atomic save during
			// startup is not lost. Also close on failed validation or startup.
			session, err := watch.open(in, flags)
			if err != nil {
				tx.rollback()
				return err
			}
			in = session.in
			defer session.close()
			run.Lifecycle = append(slices.Clip(c.Lifecycle), session)
		}
		sources, err := schema.load(in, c, tx)
		if err == nil {
			target := any(c.Options)
			if target == nil {
				target = c.Settings
			}
			err = prepare(target)
		}
		if err != nil {
			tx.rollback()
			return &UsageError{err}
		}
		tx.undo = nil
		if watch != nil {
			watch.publishInitial()
		}
		if c.ReportSources != nil {
			c.ReportSources(sources)
		}
		return run.execute(cmd, args)
	}
	return cmd, nil
}

func prepare(options any) error {
	if o, ok := options.(interface{ Complete() error }); ok {
		if err := o.Complete(); err != nil {
			return fmt.Errorf("app: complete options: %w", err)
		}
	}
	if o, ok := options.(interface{ Validate() error }); ok {
		if err := o.Validate(); err != nil {
			return fmt.Errorf("app: validate options: %w", err)
		}
	}
	return nil
}

func isNilPointer(v any) bool {
	rv := reflect.ValueOf(v)
	return rv.Kind() == reflect.Pointer && rv.IsNil()
}

// Run executes cmd with cancellation on interrupt or SIGTERM. It returns the
// execution error to main without exiting or closing caller resources.
// Embedded callers can instead use cmd.ExecuteContext directly.
func Run(cmd *cobra.Command) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return cmd.ExecuteContext(ctx)
}
