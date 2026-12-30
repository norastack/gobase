package ptr_test

import (
	"fmt"
	"slices"
	"strconv"
	"testing"

	"github.com/norastack/gobase/ptr"
)

func ExampleGet() {
	fmt.Println(ptr.Get[bool](nil))
	fmt.Println(ptr.Get(ptr.To(false)))
	// Output:
	// false false
	// false true
}

func TestAbsence(t *testing.T) {
	t.Parallel()
	if ptr.Clone[int](nil) != nil || ptr.Map[int, string](nil, nil) != nil || ptr.FromOr[int](nil, 3) != 3 || !ptr.Equal[int](nil, nil) {
		t.Fatal("absence lost")
	}
	p := ptr.To(0)
	c := ptr.Clone(p)
	if ptr.FromOr(p, 3) != 0 || p == c || !ptr.Equal(p, c) || ptr.Equal(nil, p) || *ptr.Map(p, strconv.Itoa) != "0" {
		t.Fatal("zero lost")
	}
	*c = 1
	if *p != 0 || ptr.Equal(p, c) {
		t.Fatal("copies aliased")
	}
}

func TestCloneBy(t *testing.T) {
	t.Parallel()
	p := ptr.To([]int{1})
	a, b := ptr.Clone(p), ptr.CloneBy(p, slices.Clone[[]int])
	(*a)[0] = 2
	if (*p)[0] != 2 || (*b)[0] != 1 {
		t.Fatal("unexpected shallow or deep copy")
	}
	var x any = []int{1}
	if ptr.Equal(&x, &x) {
		t.Fatal("non-comparable dynamic value")
	}
	var y any
	if !ptr.Equal(&y, &y) {
		t.Fatal("nil interface")
	}
}
