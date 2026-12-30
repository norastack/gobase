package structx_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/norastack/gobase/structx"
)

type record struct {
	Name    string
	Count   int
	Flag    *bool
	Tags    []string
	private string
}

func ExampleCopy() {
	dst := record{Name: "old", Count: 7}
	changed, err := structx.Copy(&dst, record{}, "Count")
	fmt.Println(dst.Name, dst.Count, changed, err)
	// Output: old 0 true <nil>
}

func TestCopy(t *testing.T) {
	x := record{Name: "one", Tags: []string{"a"}}
	dst := record{Name: "two", Count: 7, Flag: new(true)}
	changed, err := structx.Copy(&dst, &x, "Name", "Flag", "Tags")
	if !changed || err != nil || dst.Name != "one" || dst.Count != 7 || dst.Flag != nil {
		t.Fatal(changed, err, dst)
	}
	if changed, err = structx.Copy(&dst, x, "Name", "Flag", "Tags"); changed || err != nil {
		t.Fatal(changed, err)
	}
	x.Tags[0] = "shared"
	if dst.Tags[0] != "shared" {
		t.Fatal("expected shallow copy")
	}
	m, err := structx.Extract(x, "Flag", "Count")
	if err != nil || len(m) != 2 || m["Flag"] != (*bool)(nil) || m["Count"] != 0 {
		t.Fatal(m, err)
	}
}

func TestNoPartialChange(t *testing.T) {
	type embedded struct{ Other string }
	for i, tc := range []struct {
		src    any
		fields []string
		err    error
	}{
		{(*record)(nil), []string{"Name"}, structx.ErrSource},
		{record{}, nil, structx.ErrFields},
		{record{}, []string{"Name", "Name"}, structx.ErrFields},
		{record{}, []string{"Name", "private"}, structx.ErrAccess},
		{record{}, []string{"Name", "Missing"}, structx.ErrMissing},
		{struct{ Name, Count string }{}, []string{"Name", "Count"}, structx.ErrType},
		{struct{ Name, Other string }{}, []string{"Name", "Other"}, structx.ErrMissing},
		{struct{ *embedded }{}, []string{"Other"}, structx.ErrMissing},
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			dst := record{Name: "original", Count: 7, private: "untouched"}
			changed, err := structx.Copy(&dst, tc.src, tc.fields...)
			if changed || !errors.Is(err, tc.err) || dst.Name != "original" || dst.Count != 7 || dst.private != "untouched" {
				t.Fatal(dst, changed, err)
			}
		})
	}
	for _, dst := range []any{nil, record{}, (*record)(nil), new(int)} {
		if ok, err := structx.Copy(dst, record{}, "Name"); ok || !errors.Is(err, structx.ErrTarget) {
			t.Fatal(ok, err)
		}
	}
	if m, err := structx.Extract(record{}, "Name", "private"); m != nil || !errors.Is(err, structx.ErrAccess) {
		t.Fatal(m, err)
	}
}
