package app

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// NamedFlagSets holds flag groups in registration order. Group names affect
// help only. Use the zero value and obtain each group with FlagSet.
type NamedFlagSets struct {
	sets        []*pflag.FlagSet
	diagnostics bytes.Buffer
	persistent  *pflag.FlagSet
}

func (n *NamedFlagSets) FlagSet(name string) *pflag.FlagSet {
	for _, fs := range n.sets {
		if fs.Name() == name {
			return fs
		}
	}
	fs := pflag.NewFlagSet(name, pflag.ContinueOnError)
	fs.SetOutput(&n.diagnostics)
	n.sets = append(n.sets, fs)
	return fs
}

// pflag prints its own duplicate-name/short-hand diagnostics before panicking.
// Translate only those registration errors. Never hide unrelated user panics.
func register(c Config, name string) (groups *NamedFlagSets, err error) {
	groups = &NamedFlagSets{}
	defer func() {
		if r := recover(); r != nil {
			msg, ok := r.(string)
			if !ok || msg == "" || strings.TrimSpace(groups.diagnostics.String()) != msg ||
				!(strings.Contains(msg, "flag redefined:") || strings.Contains(msg, "shorthand")) {
				panic(r)
			}
			err = fmt.Errorf("app: %s", msg)
		}
	}()
	if c.Options != nil {
		c.Options.AddFlags(groups.FlagSet(name))
	}
	if c.Groups != nil {
		c.Groups(groups)
	}
	if c.PersistentFlags != nil {
		groups.persistent = pflag.NewFlagSet("global", pflag.ContinueOnError)
		groups.persistent.SetOutput(&groups.diagnostics)
		c.PersistentFlags.AddFlags(groups.persistent)
		groups.sets = append(groups.sets, groups.persistent)
	}
	return groups, nil
}

func sensitive(name string, extra []string) bool {
	if slices.Contains(extra, name) {
		return true
	}
	n := strings.ReplaceAll(envName(name), "_", "")
	for _, suffix := range []string{"PASSWORD", "PASSWD", "TOKEN", "APIKEY", "SECRET", "PRIVATEKEY", "AUTHORIZATION", "CREDENTIALS", "DSN", "COOKIE"} {
		if strings.HasSuffix(n, suffix) {
			return true
		}
	}
	return false
}

func setupFlags(cmd *cobra.Command, c Config) (*pflag.FlagSet, error) {
	groups, err := register(c, cmd.Name())
	if err != nil {
		return nil, err
	}
	flags := pflag.NewFlagSet(cmd.Name(), pflag.ContinueOnError)
	for _, set := range groups.sets {
		if strings.TrimSpace(set.Name()) == "" {
			return nil, errors.New("app: flag group name required")
		}
		set.SetOutput(io.Discard)
		set.VisitAll(func(f *pflag.Flag) {
			if err != nil {
				return
			}
			if flags.Lookup(f.Name) != nil {
				err = fmt.Errorf("app: duplicate flag --%s", f.Name)
				return
			}
			if f.Shorthand != "" && flags.ShorthandLookup(f.Shorthand) != nil {
				err = fmt.Errorf("app: duplicate shorthand -%s", f.Shorthand)
				return
			}
			if sensitive(f.Name, c.SensitiveFlags) {
				f.DefValue = ""
			}
			flags.AddFlag(f)
		})
		if err != nil {
			return nil, err
		}
	}
	if err := checkFlags(flags, c); err != nil {
		return nil, err
	}
	for _, key := range c.SensitiveFlags {
		if flags.Lookup(key) == nil {
			return nil, fmt.Errorf("app: unknown sensitive flag %q", key)
		}
	}
	local := pflag.NewFlagSet(cmd.Name(), pflag.ContinueOnError)
	for _, set := range groups.sets {
		if set == groups.persistent {
			cmd.PersistentFlags().AddFlagSet(set)
		} else {
			cmd.Flags().AddFlagSet(set)
			local.AddFlagSet(set)
		}
	}
	if !c.NoConfig {
		cmd.Flags().StringP("config", "c", c.ConfigFile, "Configuration file (YAML, JSON or TOML)")
	}
	if c.Groups != nil {
		groupHelp(cmd, groups)
	}
	return local, nil
}

func groupHelp(cmd *cobra.Command, groups *NamedFlagSets) {
	cmd.SetUsageFunc(func(c *cobra.Command) error {
		var b strings.Builder
		fmt.Fprintf(&b, "Usage:\n  %s\n", c.UseLine())
		if c.HasAvailableSubCommands() {
			b.WriteString("\nAvailable Commands:\n")
			for _, sub := range c.Commands() {
				if sub.IsAvailableCommand() {
					fmt.Fprintf(&b, "  %-16s %s\n", sub.Name(), sub.Short)
				}
			}
		}
		seen := make(map[string]bool)
		for _, set := range groups.sets {
			visible := pflag.NewFlagSet(set.Name(), pflag.ContinueOnError)
			set.VisitAll(func(f *pflag.Flag) {
				if c.Flags().Lookup(f.Name) == f {
					visible.AddFlag(f)
					seen[f.Name] = true
				}
			})
			if visible.HasAvailableFlags() {
				name := set.Name()
				r, size := utf8.DecodeRuneInString(name)
				fmt.Fprintf(&b, "\n%c%s flags:\n%s", unicode.ToUpper(r), name[size:], visible.FlagUsages())
			}
		}
		remaining := pflag.NewFlagSet("other", pflag.ContinueOnError)
		c.Flags().VisitAll(func(f *pflag.Flag) {
			if !seen[f.Name] {
				remaining.AddFlag(f)
			}
		})
		if remaining.HasAvailableFlags() {
			fmt.Fprintf(&b, "\nOther flags:\n%s", remaining.FlagUsages())
		}
		if c.Example != "" {
			fmt.Fprintf(&b, "\nExamples:\n%s\n", c.Example)
		}
		_, err := io.WriteString(c.OutOrStderr(), b.String())
		return err
	})
}
