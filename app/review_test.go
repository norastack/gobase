package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/norastack/gobase/app"
	"github.com/norastack/gobase/version"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func noop(*cobra.Command, []string) error { return nil }
func build(t *testing.T, c app.Config, args ...string) *cobra.Command {
	t.Helper()
	if c.Use == "" {
		c.Use = "review-svc"
	}
	if c.RunE == nil {
		c.RunE = noop
	}
	cmd, err := app.New(c)
	if err != nil {
		t.Fatal(err)
	}
	cmd.SetArgs(append([]string{}, args...))
	return cmd
}

func TestExactNumbers(t *testing.T) {
	for name, data := range map[string]string{
		"job.json": `{"batch":{"limit":9007199254740993},"counts":[1000000,9223372036854775807]}`,
		"job.yaml": "batch:\n  limit: 9007199254740993\ncounts: [1000000, 9223372036854775807]",
		"job.toml": "counts = [1000000,9223372036854775807]\nbatch.limit = 9007199254740993",
	} {
		var limit int64
		var counts []int64
		c := build(t, app.Config{ConfigFile: file(t, name, data), Options: app.FlagsFunc(func(fs *pflag.FlagSet) {
			fs.Int64Var(&limit, "batch.limit", 0, "")
			fs.Int64SliceVar(&counts, "counts", nil, "")
		})})
		if err := c.Execute(); err != nil || limit != 9007199254740993 || !slices.Equal(counts, []int64{1000000, math.MaxInt64}) {
			t.Fatal(name, err, limit, counts)
		}
	}
}

func TestRejectAmbiguity(t *testing.T) {
	inputs := []struct{ ext, text string }{
		{"json", `{"server.port":8,"server":{"port":6}}`},
		{"json", `{"SERVER.port":8,"server":{"port":6}}`},
		{"json", `{"server":{"port":8,"port":7}}`},
		{"json", `{"server":{"port":8},"SERVER":{"port":7}}`},
		{"json", `{"typo":{}}`},
		{"json", `{"tags":[null]}`},
		{"json", `{"tags":[{"x":1}]}`},
		{"json", `{"server":{"port":1.3}}`},
		{"json", `{"server":{"port":9223372036854775808}}`},
		{"json", `{"server":{"port":1}}{}`},
		{"yaml", "server.port: 7\nserver.port: 8"},
		{"yaml", "server:\n  port: 7\n---\nserver:\n  port: 8"},
		{"toml", "server.port=7\nserver.port=8"},
	}
	for _, input := range inputs {
		var o options
		err := command(t, &o, "-c", file(t, "job."+input.ext, input.text)).Execute()
		if app.ExitCode(err) != 2 || len(o.order) != 0 {
			t.Errorf("%q accepted: %v", input.text, err)
		}
	}
}

func TestRollback(t *testing.T) {
	for _, args := range [][]string{
		{"--server.port=invalid"},
		{"--bind-address=foo", "--tags=a,b", "-c", file(t, "job.yaml", "server.port: 1\nserver.timeout: invalid")},
		{"--server.port=2", "--tags=a", "extra"},
		{"--server.port=2", "--tags=b"},
	} {
		o := options{failAt: "validate"}
		cmd := command(t, &o, args...)
		if err := cmd.Execute(); err == nil || o.port != 8000 || o.addr != "localhost" || o.timeout != time.Minute || !slices.Equal(o.tags, []string{"demo"}) {
			t.Fatal(args, err, o)
		}
	}
}

func TestRegisteredConflicts(t *testing.T) {
	for _, add := range []func(*app.NamedFlagSets){
		func(g *app.NamedFlagSets) { g.FlagSet("a").Int("v", 0, ""); g.FlagSet("a").Int("v", 0, "") },
		func(g *app.NamedFlagSets) { g.FlagSet("a").Int("v", 0, ""); g.FlagSet("b").Int("v", 0, "") },
		func(g *app.NamedFlagSets) {
			g.FlagSet("a").IntP("one", "x", 0, "")
			g.FlagSet("b").IntP("two", "x", 0, "")
		},
		func(g *app.NamedFlagSets) {
			g.FlagSet("a").IntP("one", "x", 0, "")
			g.FlagSet("a").IntP("two", "x", 0, "")
		},
		func(g *app.NamedFlagSets) { g.FlagSet("a").StringP("auth", "c", "", "") },
	} {
		if _, err := app.New(app.Config{Use: "test", Groups: add, RunE: noop}); err == nil {
			t.Error("accepted duplicate")
		}
	}
	defer func() {
		if recover() != errRejected {
			t.Error("swallowed a business panic")
		}
	}()
	_, _ = app.New(app.Config{Use: "test", RunE: noop, Options: app.FlagsFunc(func(*pflag.FlagSet) { panic(errRejected) })})
}

func TestGroupedHelp(t *testing.T) {
	var b bytes.Buffer
	cmd := build(t, app.Config{Use: "na-gateway", Version: "v1.2.3", ConfigFile: "missing.yaml", SensitiveFlags: []string{"pin"},
		Groups: func(g *app.NamedFlagSets) {
			g.FlagSet("gateway").String("runtime-url", "", "target")
			g.FlagSet("log").String("log.level", "info", "threshold")
			g.FlagSet("gateway").String("api-token", "CANARY", "access")
			g.FlagSet("gateway").String("pin", "CANARY", "code")
		},
		RunE: func(*cobra.Command, []string) error { t.Fatal("started"); return nil },
	}, "--help")
	cmd.SetOut(&b)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	for _, name := range []string{"Gateway flags:", "Log flags:", "--runtime-url", "--config", "--log.level", "--version", "--api-token"} {
		if strings.Count(s, name) < 1 {
			t.Fatal(s)
		}
	}
	if strings.Contains(s, "CANARY") || strings.Index(s, "Log flags:") < strings.Index(s, "Gateway flags:") {
		t.Fatal(s)
	}
}

func TestExplicitInheritance(t *testing.T) {
	var limit int
	c := build(t, app.Config{PersistentFlags: app.FlagsFunc(func(fs *pflag.FlagSet) { fs.IntVar(&limit, "limit", 9, "") })}, "child", "--limit=3")
	c.AddCommand(&cobra.Command{Use: "child", RunE: noop})
	if err := c.Execute(); err != nil || limit != 3 {
		t.Fatal(err, limit)
	}
}

type Common struct {
	Region string `mapstructure:"region"`
}
type settings struct {
	*Common  `mapstructure:",squash"`
	Database *struct {
		Password string        `mapstructure:"password"`
		TTL      time.Duration `mapstructure:"ttl"`
		ID       uint64        `mapstructure:"id"`
		Retries  int8          `mapstructure:"retries"`
		Hosts    []string      `mapstructure:"hosts"`
	} `mapstructure:"db"`
}

func TestSettingsAndSources(t *testing.T) {
	path := file(t, "svc.json", `{"db":{"id":18446744073709551615,"password":"file","hosts":["a","b"],"ttl":"120ms"},"old-region":"file"}`)
	var s settings
	var sources map[string]app.Source
	t.Setenv("REVIEW_SVC_DB_PASSWORD", "env")
	t.Setenv("REVIEW_SVC_REGION", "env")
	c := build(t, app.Config{Settings: &s, FileOnly: []string{"db.password"}, Aliases: map[string]string{"old-region": "region"},
		ReportSources: func(m map[string]app.Source) { sources = m },
		Groups:        func(g *app.NamedFlagSets) { g.FlagSet("net").Int("port", 80, "") },
	}, "--port=0", "-c", path)
	if err := c.Execute(); err != nil {
		t.Fatal(err)
	}
	if s.Region != "env" || s.Database.Password != "file" || s.Database.TTL != 120*time.Millisecond || s.Database.ID != math.MaxUint64 || !slices.Equal(s.Database.Hosts, []string{"a", "b"}) {
		t.Fatal(s.Database)
	}
	if sources["db.password"] != app.SourceFile || sources["port"] != app.SourceCLI || sources["region"] != app.SourceEnv || sources["db.retries"] != app.SourceDefault {
		t.Fatal(sources)
	}
}
func TestSettingsFailures(t *testing.T) {
	for _, raw := range []string{`{"db":{"id":-1}}`, `{"db":{"id":1.5}}`, `{"db":{"id":2,"retries":128}}`, `{"region":"a","old-region":"b"}`, `{"db":{"ttl":"CANARY"}}`} {
		var s settings
		c := build(t, app.Config{Settings: &s, Aliases: map[string]string{"old-region": "region"}}, "-c", file(t, "job.json", raw))
		if err := c.Execute(); err == nil || s.Common != nil || s.Database != nil || strings.Contains(err.Error(), "CANARY") {
			t.Fatal(raw, err, s.Database)
		}
	}
}

func TestFileSearch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "review-svc.yaml")
	if err := os.WriteFile(path, []byte("server.port: 42"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REVIEW_SVC_CONFIG", "")
	for _, config := range []app.Config{{ConfigFile: path}, {SearchPaths: []string{t.TempDir(), dir}}} {
		var o options
		config.Options = &o
		if err := build(t, config).Execute(); err != nil || o.port != 42 {
			t.Fatal(err, o)
		}
	}
	if paths := app.SearchPaths("na-runner"); paths[len(paths)-1] != "/etc/na" {
		t.Fatal(paths)
	}
}
func TestRawVersion(t *testing.T) {
	info := version.Read("v0.2.0")
	info.GitCommit = "commit"
	cmd := build(t, app.Config{BuildInfo: &info, ConfigFile: "missing.yaml"}, "--version=raw")
	var b bytes.Buffer
	cmd.SetOut(&b)
	if code := app.RunContext(t.Context(), cmd); code != 0 {
		t.Fatal(code)
	}
	var got version.Info
	if err := json.Unmarshal(b.Bytes(), &got); err != nil || got != info {
		t.Fatal(err, got)
	}
}
func TestBeforeRunOrderAndShutdown(t *testing.T) {
	var o options
	var steps []string
	a, b := errors.New("runtime"), errors.New("stop")
	add := func(name string) app.Hook {
		return app.Hook{OnStart: func(ctx context.Context) error {
			if !slices.Equal(o.order, []string{"complete", "validate"}) {
				t.Fatal(o.order)
			}
			steps = append(steps, "start "+name)
			return nil
		}, OnStop: func(ctx context.Context) error {
			if ctx.Err() != nil {
				t.Fatal(ctx.Err())
			}
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("no deadline")
			}
			steps = append(steps, "stop "+name)
			if name == "b" {
				return b
			}
			return nil
		}}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := build(t, app.Config{Options: &o, ConfigFile: file(t, "opts.yml", "server.port: 1234"), Lifecycle: []app.Lifecycle{add("a"), add("b")},
		BeforeRun: func(*cobra.Command, []string) error { steps = append(steps, fmt.Sprint(o.port)); return nil },
		RunE:      func(*cobra.Command, []string) error { steps = append(steps, "run"); cancel(); return a },
	})
	err := cmd.ExecuteContext(ctx)
	if !errors.Is(err, a) || !errors.Is(err, b) || !slices.Equal(steps, []string{"start a", "start b", "1234", "run", "stop b", "stop a"}) {
		t.Fatal(err, steps)
	}
}
func TestStartFailureAndTimeout(t *testing.T) {
	var stopped int
	cmd := build(t, app.Config{ShutdownTimeout: 10 * time.Millisecond, Lifecycle: []app.Lifecycle{
		app.Hook{OnStop: func(ctx context.Context) error { stopped++; <-ctx.Done(); return ctx.Err() }},
		app.Hook{OnStart: func(context.Context) error { return errRejected }, OnStop: func(context.Context) error { t.Fatal("not started"); return nil }},
	}, RunE: func(*cobra.Command, []string) error { t.Fatal("ran"); return nil }})
	err := cmd.Execute()
	if !errors.Is(err, errRejected) || !errors.Is(err, context.DeadlineExceeded) || stopped != 1 {
		t.Fatal(err, stopped)
	}
}
func TestExitStatus(t *testing.T) {
	var out bytes.Buffer
	cmd := command(t, &options{}, "--server.port=CANARY")
	cmd.SetErr(&out)
	code := app.RunContext(t.Context(), cmd)
	if code != 2 || strings.Contains(out.String(), "CANARY") || strings.Count(out.String(), "\n") != 1 {
		t.Fatal(code, out.String())
	}
	for err, n := range map[error]int{nil: 0, errRejected: 1, context.Canceled: 130, context.DeadlineExceeded: 124} {
		if got := app.ExitCode(err); got != n {
			t.Fatal(got, err)
		}
	}
}

type taggedOptions struct {
	Extra string `mapstructure:"extra"`
	Name  string `mapstructure:"name"`
}

func (o *taggedOptions) AddFlags(fs *pflag.FlagSet) { fs.StringVar(&o.Name, "name", "initial", "name") }
func (o *taggedOptions) Validate() error {
	if o.Name == "invalid" {
		return errRejected
	}
	return nil
}

func TestTaggedOptions(t *testing.T) {
	for _, valid := range []bool{true, false} {
		o := taggedOptions{Extra: "old"}
		args := []string{"--name=cli"}
		if !valid {
			args[0] = "--name=invalid"
		}
		c := build(t, app.Config{Options: &o, ConfigFile: file(t, "job.yaml", "extra: fileonly\nname: file")}, args...)
		err := c.Execute()
		if valid {
			if err != nil || o.Extra != "fileonly" || o.Name != "cli" {
				t.Fatal(err, o)
			}
		} else if !errors.Is(err, errRejected) || o.Extra != "old" || o.Name != "initial" {
			t.Fatal(err, o)
		}
	}
}

func TestBeforeRunCleanup(t *testing.T) {
	stopped := false
	c := build(t, app.Config{Lifecycle: []app.Lifecycle{app.Hook{OnStop: func(context.Context) error { stopped = true; return nil }}},
		BeforeRun: func(*cobra.Command, []string) error { return errRejected }, RunE: func(*cobra.Command, []string) error { t.Fatal("ran"); return nil }})
	if err := c.Execute(); !errors.Is(err, errRejected) || !stopped {
		t.Fatal(err, stopped)
	}
}

func TestConfigSchemaConflicts(t *testing.T) {
	var s settings
	for _, cfg := range []app.Config{
		{Settings: s}, {Settings: &s, Aliases: map[string]string{"old": "absent"}},
		{Settings: &s, FileOnly: []string{"unknown"}}, {SensitiveFlags: []string{"absent"}},
		{Settings: &s, Options: app.FlagsFunc(func(fs *pflag.FlagSet) { fs.Int("db-id", 0, "") })},
		{Lifecycle: []app.Lifecycle{nil}}, {ShutdownTimeout: -1},
	} {
		cfg.Use = "demo"
		cfg.RunE = noop
		if _, err := app.New(cfg); err == nil {
			t.Fatal("bad schema accepted")
		}
	}
}

func TestLegacyGlobalVersion(t *testing.T) {
	old := pflag.CommandLine
	t.Cleanup(func() { pflag.CommandLine = old })
	pflag.CommandLine = pflag.NewFlagSet("legacy", pflag.ContinueOnError)
	legacy := pflag.CommandLine.String("version", "old", "incompatible third-party global")
	for _, mode := range []string{"", "--version", "--version=raw"} {
		var b bytes.Buffer
		var ran bool
		c := build(t, app.Config{Version: "v2", RunE: func(*cobra.Command, []string) error { ran = true; return nil }})
		if mode != "" {
			c.SetArgs([]string{mode})
		}
		c.SetOut(&b)
		if err := c.Execute(); err != nil || ran != (mode == "") || *legacy != "old" || mode != "" && !strings.Contains(b.String(), "v2") {
			t.Fatal(mode, err, ran, *legacy, b.String())
		}
	}
}

func TestGroupedSettingsAreValidatedBeforeResources(t *testing.T) {
	o := new(taggedOptions)
	called := false
	c := build(t, app.Config{Settings: o,
		Groups:    func(g *app.NamedFlagSets) { o.AddFlags(g.FlagSet("gateway")) },
		Lifecycle: []app.Lifecycle{app.Hook{OnStart: func(context.Context) error { called = true; return nil }}},
	}, "--name=invalid")
	if err := c.Execute(); !errors.Is(err, errRejected) || called || o.Name != "initial" {
		t.Fatal(err, called, o)
	}
}

func TestNullIsAStructuralError(t *testing.T) {
	var o options
	cmd := command(t, &o, "--server.port=7", "-c", file(t, "bad.json", `{"server":{"port":null}}`))
	if err := cmd.Execute(); app.ExitCode(err) != 2 || o.port != 8000 {
		t.Fatal(err, o)
	}
}

func TestCancellationDuringStartup(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	released := false
	cmd := build(t, app.Config{
		Lifecycle: []app.Lifecycle{app.Hook{OnStart: func(context.Context) error { cancel(); return nil },
			OnStop: func(ctx context.Context) error { released = ctx.Err() == nil; return ctx.Err() }}},
		RunE: func(*cobra.Command, []string) error { t.Fatal("ran"); return nil },
	})
	if err := cmd.ExecuteContext(ctx); !errors.Is(err, context.Canceled) || !released {
		t.Fatal(err, released)
	}
}

func TestSearchOrderAndExplicitOverride(t *testing.T) {
	first := file(t, "review-svc.yaml", "server.port: 101")
	second := file(t, "review-svc.yaml", "server.port: 102")
	for _, tt := range []struct {
		env  string
		args []string
		want int
	}{
		{"", nil, 101},
		{second, nil, 102},
		{second, []string{"-c", first}, 101},
	} {
		t.Setenv("REVIEW_SVC_CONFIG", tt.env)
		var o options
		c := build(t, app.Config{SearchPaths: []string{filepath.Dir(first), filepath.Dir(second)}, Options: &o}, tt.args...)
		if err := c.Execute(); err != nil || o.port != tt.want {
			t.Fatal(o, err)
		}
	}
}

func TestLoggingSensitiveFlagErrors(t *testing.T) {
	var b bytes.Buffer
	cmd := build(t, app.Config{Options: app.FlagsFunc(func(fs *pflag.FlagSet) {
		fs.Int("access-token", 1234567, "test")
	})}, "--access-token=CANARY")
	cmd.SetErr(&b)
	if code := app.RunContext(t.Context(), cmd); code != 2 || strings.Contains(b.String(), "CANARY") || strings.Contains(b.String(), "1234567") {
		t.Fatal(code, b.String())
	}
}
