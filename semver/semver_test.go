package semver_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/norastack/gobase/semver"
)

func ExampleHighest() {
	v, err := semver.Highest([]string{"v1.9.0", "v2.0.0", "v2.1.0-rc.1"}, semver.Constraints{Major: "v2"})
	fmt.Println(v, err)
	// Output: v2.0.0 <nil>
}

func TestStrict(t *testing.T) {
	for _, tag := range []string{"", "v0", "v1.2", "1.2.3", "V1.2.3", " v1.2.3", "v1.2.3 ", "v01.2.3", "v1.2.3-01", "v1.2.3+"} {
		t.Run(tag, func(t *testing.T) {
			t.Parallel()
			if _, err := semver.Parse(tag); !errors.Is(err, semver.ErrInvalid) {
				t.Fatal(err)
			}
			if n, err := semver.Compare("v1.0.0", tag); n != 0 || !errors.Is(err, semver.ErrInvalid) {
				t.Fatal(n, err)
			}
			if got, err := semver.Filter([]string{"v0.0.1", tag}, semver.Constraints{Major: "v0"}); got != nil || !errors.Is(err, semver.ErrInvalid) {
				t.Fatal(got, err)
			}
		})
	}
	v, err := semver.Parse("v0.2.3-rc.1+linux-amd64")
	if err != nil || v.Major() != "v0" || v.Prerelease() != "-rc.1" || v.Build() != "+linux-amd64" {
		t.Fatal(v, err)
	}
}

func TestSelection(t *testing.T) {
	tags := []string{"v0.5.0", "v2.1.0+first", "v2.1.0+other", "v2.1.1", "v2.2.0-rc.1", "v1.2.0"}
	c := semver.Constraints{Major: "v2", Min: "v2.1.0", Max: "v2.1.1"}
	if v, err := semver.Highest(tags, c); err != nil || v.String() != tags[1] {
		t.Fatal(v, err)
	}
	if vs, err := semver.Filter(tags, c); err != nil || len(vs) != 2 || vs[1].String() != tags[2] {
		t.Fatal(vs, err)
	}
	if v, err := semver.Highest(tags, semver.Constraints{AllowPrerelease: true}); err != nil || v.String() != tags[4] {
		t.Fatal(v, err)
	}
	if v, err := semver.Highest(tags, semver.Constraints{}); err != nil || v.String() != tags[3] {
		t.Fatal(v, err)
	}
	if _, err := semver.Highest(nil, c); !errors.Is(err, semver.ErrNoMatch) {
		t.Fatal(err)
	}
	if n, err := semver.Compare("v999999999999999999999999.0.0", "v10.0.0"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if n, err := semver.Compare("v1.0.0-rc.2", "v1.0.0-rc.10"); err != nil || n != -1 {
		t.Fatal(n, err)
	}
	for _, bad := range []semver.Constraints{{Major: "2"}, {Major: "v1.2"}, {Min: "v1"}, {Max: "v1.0"}, {Min: "v1.0.0", Max: "v1.0.0"}} {
		if _, err := semver.Filter(tags, bad); !errors.Is(err, semver.ErrConstraint) {
			t.Fatal(bad, err)
		}
	}
}
