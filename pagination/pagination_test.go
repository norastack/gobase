package pagination_test

import (
	"fmt"
	"math"
	"strconv"
	"testing"

	"github.com/norastack/gobase/pagination"
)

func ExampleWindow() {
	offset, limit, err := pagination.Window(3, 0, 20, 100)
	fmt.Println(offset, limit, err)
	// Output: 40 20 <nil>
}

func TestWindow(t *testing.T) {
	const top = math.MaxInt64
	for _, tc := range []struct {
		page, size, def, max, offset, limit int64
		err                                 error
	}{
		{1, 0, 1, 1, 0, 1, nil},
		{4, 20, 5, 20, 60, 20, nil},
		{2, top, 1, top, top, top, nil},
		{top, 1, 1, top, top - 1, 1, nil},
		{top, 2, 1, top, 0, 0, pagination.ErrOverflow},
		{3, 0, top, top, 0, 0, pagination.ErrOverflow},
		{math.MinInt64, 1, 1, 1, 0, 0, pagination.ErrPage},
		{0, 1, 1, 1, 0, 0, pagination.ErrPage},
		{1, -1, 1, 1, 0, 0, pagination.ErrSize},
		{1, 2, 1, 1, 0, 0, pagination.ErrSize},
		{1, 1, 0, 1, 0, 0, pagination.ErrBounds},
		{1, 1, 2, 1, 0, 0, pagination.ErrBounds},
	} {
		t.Run(fmt.Sprint(tc.page, "/", tc.size), func(t *testing.T) {
			t.Parallel()
			off, n, err := pagination.Window(tc.page, tc.size, tc.def, tc.max)
			if off != tc.offset || n != tc.limit || err != tc.err {
				t.Fatalf("got %d %d %v for %+v", off, n, err, tc)
			}
			a, b, e := pagination.WindowInt(tc.page, tc.size, tc.def, tc.max)
			if strconv.IntSize == 32 && (off > math.MaxInt32 || n > math.MaxInt32) {
				if a != 0 || b != 0 || e != pagination.ErrOverflow {
					t.Fatal(a, b, e)
				}
			} else if int64(a) != off || int64(b) != n || e != err {
				t.Fatal(a, b, e)
			}
		})
	}
}

func FuzzWindow(f *testing.F) {
	f.Add(int64(3), int64(0), int64(5), int64(20))
	f.Add(int64(math.MaxInt64), int64(2), int64(1), int64(2))
	f.Fuzz(func(t *testing.T, page, size, def, max int64) {
		off, n, err := pagination.Window(page, size, def, max)
		if err != nil {
			if off != 0 || n != 0 {
				t.Fatal("partial output")
			}
			return
		}
		if page < 1 || size < 0 || def < 1 || def > max || n < 1 || n > max || off < 0 || off/n != page-1 || off%n != 0 {
			t.Fatal("invalid window", off, n)
		}
	})
}
