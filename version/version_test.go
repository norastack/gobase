package version_test

import (
	"runtime"
	"testing"

	"github.com/norastack/gobase/version"
)

func TestRead(t *testing.T) {
	info := version.Read("v2.3.4")
	if info.GitVersion != "v2.3.4" || info.GoVersion != runtime.Version() || info.Compiler != runtime.Compiler || info.Platform != runtime.GOOS+"/"+runtime.GOARCH {
		t.Fatal(info)
	}
	if version.Read("").GitVersion == "" {
		t.Fatal("no default version")
	}
}
