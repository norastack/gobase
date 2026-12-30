package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Reload publishes immutable snapshots. Use one Reload per command and do not
// copy it after first use. New must return fresh, independent defaults each time.
// T may implement Options, Complete and Validate via its pointer type.
type Reload[T any] struct {
	New      func() *T
	Groups   func(*T, *NamedFlagSets)
	Debounce time.Duration
	// Check runs after validation, before replacing the old snapshot. Use it
	// to reject changes to settings that require a restart.
	Check func(current, next *T) error
	// OnError reports rejected candidates and watcher errors. It runs on the
	// watcher goroutine. Avoid logging raw values from application errors.
	OnError func(error)
	// OnChange runs synchronously after a successful replacement.
	OnChange func(*T)
	current  atomic.Pointer[T]
}

// Load returns the last good snapshot, or nil before startup validation.
// Read it once per operation. Do not mutate the returned object.
func (r *Reload[T]) Load() *T { return r.current.Load() }

// Command configures an app command with file watching. The factory supplies
// Options, Settings and Groups, so parsing never touches the live snapshot.
func (r *Reload[T]) Command(c Config) (*cobra.Command, error) {
	if r.New == nil || r.Debounce < 0 {
		return nil, errors.New("app: reload requires a factory and nonnegative debounce")
	}
	if c.NoConfig || c.Options != nil || c.Settings != nil || c.Groups != nil {
		return nil, errors.New("app: reload owns Options, Settings and Groups and requires file loading")
	}
	// Keep the startup schema stable even if the caller later reuses Config.
	c.Aliases = maps.Clone(c.Aliases)
	c.FileOnly = slices.Clone(c.FileOnly)
	c.SensitiveFlags = slices.Clone(c.SensitiveFlags)
	factory, groups, check, onChange := r.New, r.Groups, r.Check, r.OnChange
	bind := func(target *T) Config {
		cfg := c
		cfg.Settings = target
		cfg.Options, _ = any(target).(Options)
		if groups != nil {
			cfg.Groups = func(g *NamedFlagSets) { groups(target, g) }
		}
		return cfg
	}
	first := factory()
	if first == nil {
		return nil, errors.New("app: nil initial options")
	}
	plan := &watchPlan{debounce: r.Debounce, onError: r.OnError, publishInitial: func() { r.current.Store(first) }}
	plan.refresh = func(ctx context.Context, in inputs, cli []override) error {
		old := r.Load()
		next := factory()
		if next == nil || next == old || next == first {
			return errors.New("app: reload factory must return new options")
		}
		cfg := bind(next)
		// Do not re-execute Cobra hooks, callbacks or persistent CLI flags.
		cfg.PersistentFlags = nil
		// Persistent options are CLI-only and have already been checked.
		cfg.SensitiveFlags = nil
		flags, err := setupFlags(&cobra.Command{Use: c.Use}, cfg)
		if err != nil {
			return err
		}
		schema, err := newSchema(cfg, flags)
		if err != nil {
			return err
		}
		for _, o := range cli {
			f := flags.Lookup(o.name)
			if f == nil || f.Value.Type() != o.kind {
				return fmt.Errorf("app: changed flag schema for --%s", o.name)
			}
			if err := apply(f, o.value); err != nil {
				return &inputError{message: "app: cannot restore --" + o.name, cause: err}
			}
			f.Changed = true
		}
		sources, err := schema.load(in, cfg, &transaction{})
		if err != nil {
			return err
		}
		if err = prepare(next); err != nil {
			return err
		}
		if check != nil {
			if err = check(old, next); err != nil {
				return err
			}
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		r.current.Store(next)
		if c.ReportSources != nil {
			c.ReportSources(sources)
		}
		if onChange != nil {
			onChange(next)
		}
		return nil
	}
	return newCommand(bind(first), plan)
}

type override struct {
	name, kind string
	value      any
}

// Capture the parsed values before Complete can change them. Handle slice
// elements containing commas without another round of CSV parsing.
func cliValues(flags *pflag.FlagSet) []override {
	var values []override
	flags.VisitAll(func(f *pflag.Flag) {
		if !f.Changed || cliOnly(f) {
			return
		}
		var value any = f.Value.String()
		if sv, ok := f.Value.(pflag.SliceValue); ok {
			var items []any
			for _, s := range sv.GetSlice() {
				items = append(items, s)
			}
			value = items
		}
		values = append(values, override{f.Name, f.Value.Type(), value})
	})
	return values
}

type watchPlan struct {
	debounce       time.Duration
	publishInitial func()
	refresh        func(context.Context, inputs, []override) error
	onError        func(error)
}

type watchSession struct {
	*watchPlan
	watcher  *fsnotify.Watcher
	in       inputs
	cli      []override
	stop     context.CancelFunc
	done     chan struct{}
	once     sync.Once
	closeErr error
}

func (p *watchPlan) open(in inputs, flags *pflag.FlagSet) (*watchSession, error) {
	if in.path == "" {
		return nil, &UsageError{errors.New("app: reload requires a selected configuration file")}
	}
	path, err := filepath.Abs(in.path)
	if err != nil {
		return nil, err
	}
	in.path = path
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("app: create watcher: %w", err)
	}
	if err = w.Add(filepath.Dir(path)); err != nil {
		return nil, errors.Join(fmt.Errorf("app: watch config directory: %w", err), w.Close())
	}
	return &watchSession{watchPlan: p, watcher: w, in: in, cli: cliValues(flags)}, nil
}

func (s *watchSession) Start(ctx context.Context) error {
	ctx, s.stop = context.WithCancel(ctx)
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		defer s.close()
		s.loop(ctx)
	}()
	return nil
}
func (s *watchSession) close() { s.once.Do(func() { s.closeErr = s.watcher.Close() }) }
func (s *watchSession) Drain() { s.stop() }

func (s *watchSession) Stop(ctx context.Context) error {
	s.stop()
	s.close()
	select {
	case <-s.done:
		return s.closeErr
	case <-ctx.Done():
		return errors.Join(ctx.Err(), s.closeErr)
	}
}

func (s *watchSession) loop(ctx context.Context) {
	delay := s.debounce
	if delay == 0 {
		delay = 150 * time.Millisecond
	}
	timer := time.NewTimer(delay)
	timer.Stop()
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case err, ok := <-s.watcher.Errors:
			if !ok {
				return
			}
			if s.onError != nil {
				s.onError(err)
			}
			// A lost notification may have carried the final update.
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				timer.Reset(delay)
			}
		case e, ok := <-s.watcher.Events:
			if !ok {
				return
			}
			// Kubernetes volumes swap the ..data symlink instead of rewriting
			// each projected file. Editors usually replace the file via rename.
			if e.Name == filepath.Dir(s.in.path) && e.Op&(fsnotify.Rename|fsnotify.Remove) != 0 {
				if s.onError != nil {
					s.onError(errors.New("app: configuration directory removed; watcher stopped"))
				}
				return
			}
			if e.Name != s.in.path && filepath.Base(e.Name) != "..data" {
				continue
			}
			if e.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename|fsnotify.Remove) == 0 {
				continue
			}
			timer.Reset(delay)
		case <-timer.C:
			if ctx.Err() != nil {
				return
			}
			if err := s.refresh(ctx, s.in, s.cli); err != nil && ctx.Err() == nil && s.onError != nil {
				s.onError(err)
			}
		}
	}
}
