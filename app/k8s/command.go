// Package k8s adapts component-base flag groups to app without installing
// Kubernetes globals or reconfiguring klog.
package k8s

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/norastack/gobase/app"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	cliflag "k8s.io/component-base/cli/flag"
)

// Options is the component-base flag contract used by existing services.
// Pass a pointer to a fresh options struct for each command.
type Options interface {
	Flags() cliflag.NamedFlagSets
}

// New retains group order, flag values, help and validation. Explicitly omit
// legacy flags (for example "config") when app owns their replacements.
func New(c app.Config, opts Options, omit ...string) (*cobra.Command, error) {
	v := reflect.ValueOf(opts)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return nil, errors.New("k8s: expected non-nil options struct pointer")
	}
	if c.Options != nil || c.Settings != nil {
		return nil, errors.New("k8s: Options and Settings supplied by adapter")
	}
	sets := opts.Flags()
	groups, err := Groups(sets, omit...)
	if err != nil {
		return nil, err
	}
	extra := c.Groups
	c.Groups = func(g *app.NamedFlagSets) {
		groups(g)
		if extra != nil {
			extra(g)
		}
	}
	c.Settings = opts
	c.Options = lifecycle{opts}
	cmd, err := app.New(c)
	if err != nil {
		return nil, err
	}
	if sets.NormalizeNameFunc != nil {
		cmd.SetGlobalNormalizationFunc(sets.NormalizeNameFunc)
	}
	return cmd, nil
}

// Groups imports native flag groups for use with app.Config.Groups. The new
// flag sets share bound values, not the original flag metadata or error policy.
func Groups(sets cliflag.NamedFlagSets, omit ...string) (func(*app.NamedFlagSets), error) {
	order := slices.Clone(sets.Order)
	seen := make(map[string]bool)
	for _, name := range order {
		if seen[name] || sets.FlagSets[name] == nil {
			return nil, fmt.Errorf("k8s: duplicate or missing flag set %q", name)
		}
		seen[name] = true
	}
	for _, name := range slices.Sorted(maps.Keys(sets.FlagSets)) {
		if sets.FlagSets[name] == nil {
			return nil, fmt.Errorf("k8s: nil flag set %q", name)
		}
		if !seen[name] {
			order = append(order, name)
		}
	}
	skip := make(map[string]bool, len(omit))
	for _, key := range omit {
		skip[key] = true
	}
	return func(g *app.NamedFlagSets) {
		for _, name := range order {
			src := sets.FlagSets[name]
			dst := g.FlagSet(name)
			src.VisitAll(func(f *pflag.Flag) {
				if skip[f.Name] {
					return
				}
				cloned := *f
				cloned.Annotations = maps.Clone(f.Annotations)
				for k, values := range cloned.Annotations {
					cloned.Annotations[k] = slices.Clone(values)
				}
				cloned.Changed = false
				dst.AddFlag(&cloned)
			})
		}
	}, nil
}

// The flags come from Groups. Forward the two validation signatures in use
// by Kubernetes-style options without registering the flags twice.
type lifecycle struct{ Options }

func (l lifecycle) AddFlags(*pflag.FlagSet) {}
func (l lifecycle) Complete() error {
	if c, ok := l.Options.(interface{ Complete() error }); ok {
		return c.Complete()
	}
	return nil
}
func (l lifecycle) Validate() error {
	switch v := l.Options.(type) {
	case interface{ Validate() error }:
		return v.Validate()
	case interface{ Validate() []error }:
		return errors.Join(v.Validate()...)
	default:
		return nil
	}
}
