package app_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/norastack/gobase/app"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type reloadOptions struct {
	Port      int
	Workers   int
	Region    string `mapstructure:"region"`
	Token     string `mapstructure:"token"`
	Labels    []string
	Completed int
}

func (o *reloadOptions) AddFlags(f *pflag.FlagSet) {
	f.IntVar(&o.Port, "port", 80, "")
	f.StringSliceVar(&o.Labels, "labels", nil, "")
}
func (o *reloadOptions) Complete() error {
	o.Completed++
	if o.Region == "incomplete" {
		return errors.New("incomplete")
	}
	return nil
}
func (o *reloadOptions) Validate() error {
	if o.Workers <= 0 {
		return errors.New("invalid workers")
	}
	return nil
}
func reloadFactory() *reloadOptions { return &reloadOptions{Region: "default"} }
func reloadGroups(o *reloadOptions, g *app.NamedFlagSets) {
	g.FlagSet("worker").IntVar(&o.Workers, "worker.count", 1, "")
}
func waitFor[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(4 * time.Second):
		t.Fatal("timeout waiting for notification")
		panic("unreachable")
	}
}
func replace(t *testing.T, path, body string) {
	t.Helper()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func TestReloadPriorityRollbackAndShutdown(t *testing.T) {
	path := file(t, "worker.yaml", "worker.count: 2\nport: 1\nold-region: file\ntoken: first")
	t.Setenv("DEMO_REGION", "env")
	t.Setenv("DEMO_TOKEN", "do-not-use")
	t.Setenv("DEMO_PORT", "222")
	changes := make(chan *reloadOptions, 16)
	rejected := make(chan error, 16)
	live := &app.Reload[reloadOptions]{
		New: reloadFactory, Groups: reloadGroups, Debounce: 20 * time.Millisecond,
		Check: func(old, next *reloadOptions) error {
			if next.Token == "restart" {
				return errors.New("restart required")
			}
			return nil
		},
		OnChange: func(o *reloadOptions) { changes <- o },
		OnError:  func(err error) { rejected <- err },
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{})
	done := make(chan error, 1)
	cmd, err := live.Command(app.Config{
		Use: "demo", FileOnly: []string{"token"}, Aliases: map[string]string{"old-region": "region"},
		RunE: func(c *cobra.Command, _ []string) error { close(started); <-c.Context().Done(); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd.SetArgs([]string{"-c", path, "--port=0", "--labels=a,b", `--labels="c,d"`})
	go func() { done <- cmd.ExecuteContext(ctx) }()
	waitFor(t, started)
	first := live.Load()
	check := func(o *reloadOptions, count int, region, token string) {
		t.Helper()
		if o == nil || o.Workers != count || o.Region != region || o.Token != token || o.Port != 0 || o.Completed != 1 || !slices.Equal(o.Labels, []string{"a", "b", "c,d"}) {
			t.Fatalf("bad snapshot: %+v", o)
		}
	}
	check(first, 2, "env", "first")
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				default:
				}
				o := live.Load()
				if o.Completed != 1 || o.Workers < 1 || o.Port != 0 {
					t.Errorf("partial state: %+v", o)
					return
				}
				runtime.Gosched()
			}
		})
	}
	for _, bad := range []string{"worker.count: 0", "bad: [", "token: restart", "unknown: 1"} {
		replace(t, path, bad)
		if err := waitFor(t, rejected); err == nil || live.Load() != first {
			t.Fatal(err, live.Load())
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(waitFor(t, rejected), os.ErrNotExist) || live.Load() != first {
		t.Fatal("lost snapshot on delete")
	}
	t.Setenv("DEMO_REGION", "new-env")
	replace(t, path, "worker.count: 7\nport: 8\ntoken: second\n")
	next := waitFor(t, changes)
	check(next, 7, "new-env", "second")
	if first == next {
		t.Fatal("reused options")
	}
	check(first, 2, "env", "first")
	if err := os.Unsetenv("DEMO_REGION"); err != nil {
		t.Fatal(err)
	}
	replace(t, path, "old-region: updated\n")
	check(waitFor(t, changes), 1, "updated", "")
	replace(t, path, "token: third\n")
	check(waitFor(t, changes), 1, "default", "third")
	cancel()
	readers.Wait()
	if err := waitFor(t, done); err != nil {
		t.Fatal(err)
	}
	replace(t, path, "worker.count: 5\n")
	select {
	case <-changes:
		t.Fatal("watcher still running")
	case <-time.After(80 * time.Millisecond):
	}
}

func TestReloadAtomicProjection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires symlink support")
	}
	dir := t.TempDir()
	for i := 1; i <= 2; i++ {
		path := filepath.Join(dir, fmt.Sprintf("v%d", i))
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "settings.yaml"), fmt.Appendf(nil, "worker.count: %d", i), 0600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(to, name string) {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	link("v1", "..data")
	link("..data/settings.yaml", "settings.yaml")
	changed := make(chan int, 4)
	live := app.Reload[reloadOptions]{New: reloadFactory, Groups: reloadGroups, Debounce: 10 * time.Millisecond,
		OnChange: func(o *reloadOptions) { changed <- o.Workers }}
	cmd, err := live.Command(app.Config{Use: "worker", SearchPaths: []string{dir}, ConfigFile: filepath.Join(dir, "settings.yaml"),
		RunE: func(*cobra.Command, []string) error {
			if live.Load().Workers != 1 {
				t.Fatal(live.Load())
			}
			link("v2", "..data_tmp")
			if err := os.Rename(filepath.Join(dir, "..data_tmp"), filepath.Join(dir, "..data")); err != nil {
				return err
			}
			if got := waitFor(t, changed); got != 2 {
				t.Fatal(got)
			}
			return nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
}

func TestReloadRequiresValidSource(t *testing.T) {
	for _, bad := range []app.Config{{Use: "bad", NoConfig: true}, {Use: "bad", Options: &options{}}, {Use: "bad", Settings: &options{}}} {
		live := app.Reload[reloadOptions]{New: reloadFactory}
		bad.RunE = noop
		if _, err := live.Command(bad); err == nil {
			t.Fatal(bad)
		}
	}
	for _, path := range []string{"", file(t, "settings.json", `{"unknown":123}`)} {
		live := app.Reload[reloadOptions]{New: reloadFactory, Groups: reloadGroups}
		cmd, err := live.Command(app.Config{Use: "missing-test", ConfigFile: path, RunE: noop})
		if err != nil {
			t.Fatal(err)
		}
		cmd.SetArgs([]string{})
		if err := cmd.Execute(); err == nil || live.Load() != nil {
			t.Fatal(err)
		}
	}
}

func TestReloadStartupGapAndDebounce(t *testing.T) {
	path := file(t, "sample.yaml", "worker.count: 1")
	changes := make(chan int, 10)
	live := app.Reload[reloadOptions]{New: reloadFactory, Groups: reloadGroups, Debounce: 40 * time.Millisecond,
		OnChange: func(o *reloadOptions) { changes <- o.Workers }}
	cmd, err := live.Command(app.Config{Use: "test", ConfigFile: path,
		Lifecycle: []app.Lifecycle{app.Hook{OnStart: func(context.Context) error {
			for i := 2; i <= 4; i++ {
				replace(t, path, fmt.Sprintf("worker.count: %d", i))
			}
			return nil
		}}},
		RunE: func(*cobra.Command, []string) error {
			if got := waitFor(t, changes); got != 4 {
				t.Fatal(got)
			}
			select {
			case <-changes:
				t.Fatal("not debounced")
			case <-time.After(100 * time.Millisecond):
			}
			return nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
}

func TestReloadCancellationDuringValidation(t *testing.T) {
	path := file(t, "example.yaml", "worker.count: 2")
	entered, release := make(chan struct{}), make(chan struct{})
	live := app.Reload[reloadOptions]{New: reloadFactory, Groups: reloadGroups, Debounce: time.Millisecond,
		Check: func(old, next *reloadOptions) error { close(entered); <-release; return nil }}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd, err := live.Command(app.Config{Use: "worker", ConfigFile: path, RunE: func(*cobra.Command, []string) error {
		replace(t, path, "worker.count: 3")
		waitFor(t, entered)
		cancel()
		close(release)
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	cmd.SetArgs([]string{})
	if err := cmd.ExecuteContext(ctx); err != nil {
		t.Fatal(err)
	}
	if live.Load().Workers != 2 {
		t.Fatal("published canceled candidate")
	}
}

func TestReloadHelpWithoutFile(t *testing.T) {
	live := app.Reload[reloadOptions]{New: reloadFactory, Groups: reloadGroups}
	cmd, err := live.Command(app.Config{Use: "worker", RunE: noop})
	if err != nil {
		t.Fatal(err)
	}
	cmd.SetOut(io.Discard)
	cmd.SetArgs([]string{"--help"})
	if err := cmd.Execute(); err != nil || live.Load() != nil {
		t.Fatal(err, live.Load())
	}
}
