package app

import (
	"encoding/json"

	"github.com/norastack/gobase/version"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Keep Cobra's native early-exit path, before loading files or starting hooks.
type versionValue struct {
	pflag.Value
	cmd  *cobra.Command
	info version.Info
}

func (v *versionValue) Set(raw string) error {
	if raw == "raw" {
		data, err := json.Marshal(v.info)
		if err != nil {
			return err
		}
		if v.cmd.Annotations == nil {
			v.cmd.Annotations = map[string]string{}
		}
		v.cmd.Annotations["gobase.build"] = string(data)
		v.cmd.SetVersionTemplate("{{index .Annotations \"gobase.build\"}}\n")
		raw = "true"
	}
	return v.Value.Set(raw)
}

func installVersion(cmd *cobra.Command, info version.Info) {
	if info.GitVersion == "" {
		return
	}
	// Cobra's InitDefaultVersionFlag imports pflag.CommandLine first.
	// A dependency may already own a non-bool --version. Shadow it locally.
	flags := cmd.Flags()
	short := ""
	if flags.ShorthandLookup("v") == nil && cmd.PersistentFlags().ShorthandLookup("v") == nil && pflag.CommandLine.ShorthandLookup("v") == nil {
		short = "v"
	}
	flags.BoolP("version", short, false, "Show version (use --version=raw for build metadata)")
	f := flags.Lookup("version")
	f.Value = &versionValue{f.Value, cmd, info}

}
