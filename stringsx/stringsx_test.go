package stringsx_test

import (
	"fmt"
	"slices"
	"testing"
	"unicode/utf8"

	"github.com/norastack/gobase/stringsx"
)

func ExampleUniqueTrimmed() {
	fmt.Println(stringsx.UniqueTrimmed([]string{" a", "b", "a ", "", "A"}))
	// Output: [a b A]
}

func TestOrder(t *testing.T) {
	in := []string{"a", "b", "b", "a", "c", "b", "c"}
	for _, tc := range []struct {
		name string
		run  func([]string) []string
		want []string
	}{
		{"diff", func(v []string) []string { return stringsx.Diff(v, []string{"b"}) }, []string{"a", "a", "c", "c"}},
		{"include", func(v []string) []string { return stringsx.Include([]string{"c", "a"}, v) }, []string{"a", "a", "c", "c"}},
		{"unique", stringsx.Unique, []string{"a", "b", "c"}},
		{"frequency", stringsx.FrequencySort, []string{"b", "a", "c"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := tc.run(in)
			if !slices.Equal(result, tc.want) {
				t.Fatal(result)
			}
			result[0] = "changed"
			if in[0] != "a" {
				t.Fatal("input changed")
			}
		})
	}
	if stringsx.UniqueTrimmed([]string{" ", "\u3000"}) != nil || stringsx.Unique(nil) != nil {
		t.Fatal("empty output")
	}
}

func TestNames(t *testing.T) {
	for _, tc := range []struct{ in, snake, pascal, camel string }{
		{"HTTPServer2ID", "http_server2_id", "HttpServer2Id", "httpServer2Id"},
		{"_déjà__vu-Été", "déjà_vu_été", "DéjàVuÉté", "déjàVuÉté"},
		{"cafe\u0301Order", "cafe\u0301_order", "Cafe\u0301Order", "cafe\u0301Order"},
		{"HTT\u0301PE\u0301ditor", "htt\u0301p_e\u0301ditor", "Htt\u0301pE\u0301ditor", "htt\u0301pE\u0301ditor"},
		{"文件_名称", "文件_名称", "文件名称", "文件名称"},
		{"---", "", "", ""},
	} {
		if stringsx.SnakeCase(tc.in) != tc.snake || stringsx.PascalCase(tc.in) != tc.pascal || stringsx.CamelCase(tc.in) != tc.camel {
			t.Fatal(tc)
		}
	}
}

func FuzzReverse(f *testing.F) {
	f.Add("a中文🙃")
	f.Fuzz(func(t *testing.T, s string) {
		if utf8.ValidString(s) && stringsx.Reverse(stringsx.Reverse(s)) != s {
			t.Fatal("rune round trip")
		}
	})
}
