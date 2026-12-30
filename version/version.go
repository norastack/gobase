// Package version describes the running executable, not the gobase module.
package version

import (
	"runtime"
	"runtime/debug"
)

// Info is the machine-readable build information printed by --version=raw.
type Info struct {
	GitVersion   string `json:"gitVersion"`
	GitCommit    string `json:"gitCommit,omitempty"`
	GitTreeState string `json:"gitTreeState,omitempty"`
	BuildDate    string `json:"buildDate,omitempty"`
	GoVersion    string `json:"goVersion"`
	Compiler     string `json:"compiler"`
	Platform     string `json:"platform"`
}

// Read uses module and VCS metadata embedded by go build. An explicit
// application version overrides the main module version.
func Read(version string) Info {
	info := Info{GitVersion: version, GoVersion: runtime.Version(), Compiler: runtime.Compiler, Platform: runtime.GOOS + "/" + runtime.GOARCH}
	if build, ok := debug.ReadBuildInfo(); ok {
		if info.GitVersion == "" {
			info.GitVersion = build.Main.Version
		}
		for _, s := range build.Settings {
			switch s.Key {
			case "vcs.revision":
				info.GitCommit = s.Value
			case "vcs.modified":
				info.GitTreeState = "clean"
				if s.Value == "true" {
					info.GitTreeState = "dirty"
				}
			}
		}
	}
	if info.GitVersion == "" || info.GitVersion == "(devel)" {
		info.GitVersion = "dev"
	}
	return info
}
