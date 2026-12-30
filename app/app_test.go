package app_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/norastack/gobase/app"
	"github.com/norastack/gobase/log"
	logflags "github.com/norastack/gobase/log/pflag"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type options struct {
	port    int
	dry     bool
	addr    string
	timeout time.Duration
	tags    []string
	order   []string
	failAt  string
}

func (o *options) AddFlags(fs *pflag.FlagSet) {
	fs.IntVar(&o.port, "server.port", 8000, "port")
	fs.StringVar(&o.addr, "bind-address", "localhost", "address")
	fs.BoolVar(&o.dry, "dry-run", true, "only simulate")
	fs.DurationVar(&o.timeout, "server.timeout", time.Minute, "request timeout")
	fs.StringSliceVar(&o.tags, "tags", []string{"demo"}, "tags")
}

var errRejected = errors.New("rejected")

func (o *options) stage(name string) error {
	o.order = append(o.order, name)
	if name == o.failAt {
		return errRejected
	}
	return nil
}
func (o *options) Complete() error                    { return o.stage("complete") }
func (o *options) Validate() error                    { return o.stage("validate") }
func (o *options) run(*cobra.Command, []string) error { return o.stage("run") }

func command(t *testing.T, o *options, args ...string) *cobra.Command {
	t.Helper()
	cmd, err := app.New(app.Config{Use: "probe-test", Version: "1.2.3", Options: o, RunE: o.run})
	if err != nil {
		t.Fatal(err)
	}
	cmd.SetArgs(append([]string{}, args...))
	return cmd
}
func file(t *testing.T, name, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPriority(t *testing.T) {
	path := file(t, "settings.yaml", "server:\n  port: 9100\n  timeout: 350ms\nbind-address: internal\ntags: [one, 'two,three']\n")
	var a options
	if err := command(t, &a).ExecuteContext(t.Context()); err != nil || a.port != 8000 {
		t.Fatal(err, a)
	}
	var b options
	c := command(t, &b, "-c", path)
	if err := c.ExecuteContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if b.port != 9100 || b.timeout != 350*time.Millisecond || !slices.Equal(b.tags, []string{"one", "two,three"}) || c.Flags().Changed("server.port") {
		t.Fatal(b)
	}
	t.Setenv("PROBE_TEST_CONFIG", path)
	t.Setenv("PROBE_TEST_SERVER_PORT", "9200")
	t.Setenv("PROBE_TEST_BIND_ADDRESS", "")
	t.Setenv("PROBE_TEST_TAGS", "env,foo")
	var d options
	if err := command(t, &d).ExecuteContext(t.Context()); err != nil || d.port != 9200 || d.addr != "" || !slices.Equal(d.tags, []string{"env", "foo"}) {
		t.Fatal(err, d)
	}
	var e options
	c = command(t, &e, "--dry-run=false", "--server.port=0", "--tags=cli", "--tags=bar", "--bind-address=")
	if err := c.ExecuteContext(t.Context()); err != nil || e.port != 0 || e.dry || e.addr != "" || !slices.Equal(e.tags, []string{"cli", "bar"}) || !c.Flags().Changed("server.port") {
		t.Fatal(err, e)
	}
	if !slices.Equal(e.order, []string{"complete", "validate", "run"}) {
		t.Fatal(e.order)
	}
}

func TestExplicitPathAndFormats(t *testing.T) {
	t.Setenv("PROBE_TEST_CONFIG", "does-not-exist.yaml")
	for name, contents := range map[string]string{"input.json": `{"server":{"port":9000}}`, "input.toml": "[server]\nport=9000\n"} {
		var o options
		if err := command(t, &o, "--config", file(t, name, contents)).ExecuteContext(t.Context()); err != nil || o.port != 9000 {
			t.Fatal(err, o)
		}
	}
}

func TestRejectBadInput(t *testing.T) {
	for _, args := range [][]string{
		{"-c", file(t, "wrong.yaml", "server:\n  porrt: 9")},
		{"-c", file(t, "null.yaml", "dry-run: null")},
		{"--config="},
		{"--config", file(t, "bad-option.json", `{"server":{"timeout":true}}`)},
		{"-c", file(t, "bad.yaml", "server: [CANARY")},
		{"-c", file(t, "list.yaml", "bind-address: [wrong]")},
		{"-c", file(t, "type.toml", "server.port='CANARY'")},
		{"--server.port=CANARY"},
		{"--unknown"},
		{"positional"},
	} {
		var o options
		var output bytes.Buffer
		cmd := command(t, &o, args...)
		cmd.SetOut(&output)
		cmd.SetErr(&output)
		err := cmd.ExecuteContext(t.Context())
		if err == nil || len(o.order) > 0 || output.Len() != 0 || strings.Contains(err.Error(), "CANARY") {
			t.Errorf("%q: %v, output=%q, order=%s", args, err, output.String(), o.order)
		}
	}
	var o options
	if err := command(t, &o, "-c", filepath.Join(t.TempDir(), "absent.yaml")).ExecuteContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	t.Setenv("PROBE_TEST_SERVER_TIMEOUT", "CANARY")
	if err := command(t, &o).ExecuteContext(t.Context()); err == nil || strings.Contains(err.Error(), "CANARY") || len(o.order) != 0 {
		t.Fatal(err)
	}
}

func TestShortCircuit(t *testing.T) {
	for i, stage := range []string{"complete", "validate", "run"} {
		o := &options{failAt: stage}
		if err := command(t, o).ExecuteContext(t.Context()); !errors.Is(err, errRejected) || len(o.order) != i+1 {
			t.Fatal(err, o.order)
		}
	}
	for flag, want := range map[string]string{"--help": "--server.port", "--version": "1.2.3"} {
		var o options
		b := new(bytes.Buffer)
		c := command(t, &o, "-c", "missing.yaml", flag)
		c.SetOut(b)
		if err := c.ExecuteContext(t.Context()); err != nil || len(o.order) != 0 || !strings.Contains(b.String(), want) {
			t.Fatal(err, o.order, b.String())
		}
	}
}

func TestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan struct{})
	c, err := app.New(app.Config{Use: "serve", NoConfig: true, RunE: func(cmd *cobra.Command, _ []string) error {
		close(ready)
		<-cmd.Context().Done()
		return cmd.Context().Err()
	}})
	if err != nil {
		t.Fatal(err)
	}
	c.SetArgs([]string{})
	done := make(chan error, 1)
	go func() { done <- c.ExecuteContext(ctx) }()
	select {
	case <-ready:
		cancel()
	case <-time.After(2 * time.Second):
		t.Fatal("did not start")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("did not exit")
	}
	var o options
	if err := command(t, &o).ExecuteContext(ctx); !errors.Is(err, context.Canceled) || len(o.order) != 0 {
		t.Fatal(err, o.order)
	}
}

func TestInvalidSpec(t *testing.T) {
	run := func(*cobra.Command, []string) error { return nil }
	for _, c := range []app.Config{
		{}, {Use: "test", RunE: run, Options: (*options)(nil)}, {Use: "test"}, {Use: "test", RunE: run, NoConfig: true, ConfigFile: "x.yml"},
		{Use: "test", RunE: run, Options: app.FlagsFunc(func(fs *pflag.FlagSet) { fs.String("config", "", "") })},
		{Use: "test", RunE: run, Options: app.FlagsFunc(func(fs *pflag.FlagSet) { fs.Int("a.b", 0, ""); fs.String("a-b", "", "") })},
		{Use: "test", RunE: run, Options: app.FlagsFunc(func(fs *pflag.FlagSet) { fs.Int("a.b", 0, ""); fs.String("a.b.c", "", "") })},
	} {
		if cmd, err := app.New(c); err == nil || cmd != nil {
			t.Fatal(c.Use)
		}
	}
}

func TestSubcommand(t *testing.T) {
	t.Setenv("MY_CLI_APPLY_SERVER_PORT", "9001")
	var o options
	child, err := app.New(app.Config{Use: "apply FILE", Args: cobra.ExactArgs(1), Options: &o, RunE: func(cmd *cobra.Command, args []string) error {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), args[0], o.port)
		return err
	}})
	if err != nil {
		t.Fatal(err)
	}
	root := &cobra.Command{Use: "my-cli"}
	root.AddCommand(child)
	root.SetArgs([]string{"apply", "test.txt"})
	var b bytes.Buffer
	root.SetOut(&b)
	if err := app.Run(root); err != nil || b.String() != "test.txt 9001\n" {
		t.Fatal(err, b.String())
	}
}

func TestIsolation(t *testing.T) {
	for i := range 8 {
		path := file(t, "config.yaml", fmt.Sprintf("server.port: %d", i))
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			var opt options
			if err := command(t, &opt, "-c", path).ExecuteContext(t.Context()); err != nil || opt.port != i {
				t.Fatal(err, opt)
			}
		})
	}
}

func TestLogIntegration(t *testing.T) {
	var b bytes.Buffer
	cfg := log.NewConfig("gateway")
	cfg.Output = &b
	c, err := app.New(app.Config{Use: "gateway", EnvPrefix: "GATEWAY_TEST", Options: app.FlagsFunc(func(fs *pflag.FlagSet) { logflags.AddFlags(fs, &cfg) }),
		RunE: func(cmd *cobra.Command, _ []string) error {
			l, err := log.New(cfg)
			if err != nil {
				return err
			}
			l.Info("filtered")
			l.Warnw("ready", "pin", "CANARY")
			return l.Close()
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GATEWAY_TEST_LOG_LEVEL", "error")
	c.SetArgs([]string{"-c", file(t, "app.yaml", "log:\n  level: debug\n  redact-keys: [pin]\n  sampling:\n    enabled: true\n    tick: 2s\n"), "--log.level=warn"})
	if err := c.ExecuteContext(t.Context()); err != nil || cfg.Sampling.Tick != 2*time.Second || !*cfg.Sampling.Enabled || !strings.Contains(b.String(), "[REDACTED]") || strings.Contains(b.String(), "CANARY") || strings.Contains(b.String(), "filtered") {
		t.Fatal(err, b.String())
	}
}

func TestLegacyLogFlagsHaveCLIPriority(t *testing.T) {
	cfg := log.NewConfig("worker")
	c, err := app.New(app.Config{Use: "test-worker", Options: app.FlagsFunc(func(fs *pflag.FlagSet) { logflags.AddFlags(fs, &cfg) }), RunE: func(*cobra.Command, []string) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_WORKER_LOG_STACKTRACE_LEVEL", "error")
	c.SetArgs([]string{"--config", file(t, "config.yaml", "log:\n  add-caller: true\n"), "--log.disable-caller", "--log.disable-stacktrace"})
	if err := c.ExecuteContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if cfg.AddCaller || cfg.StacktraceLevel != "off" {
		t.Fatalf("explicit CLI lost: caller=%v stack=%s", cfg.AddCaller, cfg.StacktraceLevel)
	}
}

func TestNoConfigStillReadsEnvironment(t *testing.T) {
	t.Setenv("SIMPLE_CONFIG", "does-not-exist.yaml")
	t.Setenv("SIMPLE_SERVER_PORT", "21")
	var o options
	c, err := app.New(app.Config{Use: "simple", Options: &o, NoConfig: true, RunE: o.run})
	if err != nil {
		t.Fatal(err)
	}
	c.SetArgs([]string{})
	if err := c.ExecuteContext(t.Context()); err != nil || o.port != 21 || c.Flags().Lookup("config") != nil {
		t.Fatal(err, o)
	}
}

func TestFilelessCommand(t *testing.T) {
	var ran bool
	c, err := app.New(app.Config{Use: "demo", RunE: func(*cobra.Command, []string) error { ran = true; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	c.SetArgs([]string{})
	if err := c.ExecuteContext(t.Context()); err != nil || !ran {
		t.Fatal(err)
	}
}
