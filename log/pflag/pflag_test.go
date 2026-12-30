package pflag_test

import (
	"testing"
	"time"

	"github.com/norastack/gobase/log"
	adapter "github.com/norastack/gobase/log/pflag"
	"github.com/spf13/pflag"
)

func TestCLI(t *testing.T) {
	c := log.NewConfig("api")
	fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
	adapter.AddFlags(fs, &c)
	if *c.Sampling.Enabled {
		t.Fatal("unexpected sampling")
	}
	err := fs.Parse([]string{"--log.level=warn", "--log.disable-caller=false", "--log.disable-stacktrace", "--log.output-paths=stderr,worker.log", "--log.sampling.enabled", "--log.sampling.tick=2s", "--log.sampling.initial=9"})
	if err != nil {
		t.Fatal(err)
	}
	if !c.AddCaller || c.StacktraceLevel != "off" || c.Level != "warn" || len(c.OutputPaths) != 2 || !*c.Sampling.Enabled || c.Sampling.Tick != 2*time.Second || c.Sampling.Initial != 9 {
		t.Fatal(c)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}
