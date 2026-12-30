package k8s_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/norastack/gobase/app"
	"github.com/norastack/gobase/app/k8s"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	cliflag "k8s.io/component-base/cli/flag"
)

type options struct {
	Addr, Level, Token, Config string
	order                      []string
}

func (o *options) Flags() (g cliflag.NamedFlagSets) {
	g.NormalizeNameFunc = cliflag.WordSepNormalizeFunc
	g.FlagSet("gateway").StringVar(&o.Addr, "listen-address", "default", "address")
	g.FlagSet("log").StringVar(&o.Level, "log.level", "info", "level")
	g.FlagSet("global").StringVarP(&o.Config, "config", "c", "", "legacy config")
	g.FlagSet("gateway").StringVar(&o.Token, "auth-token", "CANARY", "credential")
	return g
}
func (o *options) Complete() error { o.order = append(o.order, "complete"); return nil }

var errInvalid = errors.New("bad address")

func (o *options) Validate() []error {
	o.order = append(o.order, "validate")
	if o.Addr == "bad" {
		return []error{errInvalid}
	}
	return nil
}
func TestNativeOptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.yaml")
	if err := os.WriteFile(path, []byte("listen-address: file\nlog:\n  level: info\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NA_GATEWAY_LOG_LEVEL", "debug")
	for _, args := range [][]string{{"--help"}, {"--listen_address=cli"}, {"--listen-address=bad"}, {}} {
		o := new(options)
		cmd, err := k8s.New(app.Config{Use: "na-gateway", Version: "test", ConfigFile: path, RunE: func(*cobra.Command, []string) error { o.order = append(o.order, "run"); return nil }}, o, "config")
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		cmd.SetOut(&buf)
		cmd.SetArgs(args)
		err = cmd.Execute()
		switch {
		case len(args) == 0:
			if err != nil || o.Addr != "file" || o.Level != "debug" {
				t.Fatal(o, err)
			}
		case args[0] == "--help":
			out := buf.String()
			if err != nil || len(o.order) != 0 || strings.Contains(out, "CANARY") || !strings.Contains(out, "Gateway flags:") || strings.Index(out, "Log flags:") < strings.Index(out, "Gateway flags:") || strings.Count(out, "--config") != 1 {
				t.Fatal(out, o, err)
			}
		case args[0] == "--listen_address=cli":
			if err != nil || o.Addr != "cli" || !slices.Equal(o.order, []string{"complete", "validate", "run"}) {
				t.Fatal(o, err)
			}
		default:
			if !errors.Is(err, errInvalid) || !slices.Equal(o.order, []string{"complete", "validate"}) {
				t.Fatal(o, err)
			}
		}
	}
}
func TestConflicts(t *testing.T) {
	c := app.Config{Use: "svc", RunE: func(*cobra.Command, []string) error { return nil }}
	if _, err := k8s.New(c, new(options)); err == nil {
		t.Fatal("config conflict")
	}
	if _, err := k8s.New(c, (*options)(nil)); err == nil {
		t.Fatal("typed nil")
	}
	if _, err := k8s.Groups(cliflag.NamedFlagSets{Order: []string{"missing"}}); err == nil {
		t.Fatal("missing set")
	}
	c.Groups = func(n *app.NamedFlagSets) { n.FlagSet("extra").String("listen-address", "", "") }
	if _, err := k8s.New(c, new(options), "config"); err == nil {
		t.Fatal("duplicate flag")
	}
}
func TestMetadataIsCopied(t *testing.T) {
	fs := pflag.NewFlagSet("log", pflag.ContinueOnError)
	fs.String("token", "CANARY", "")
	groups, err := k8s.Groups(cliflag.NamedFlagSets{FlagSets: map[string]*pflag.FlagSet{"log": fs}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := app.New(app.Config{Use: "svc", Groups: groups, RunE: func(*cobra.Command, []string) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if fs.Lookup("token").DefValue != "CANARY" || c.Flags().Lookup("token").DefValue != "" {
		t.Fatal("metadata shared")
	}
}
