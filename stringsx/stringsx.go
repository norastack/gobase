// Package stringsx provides ordered string collection operations and
// deterministic Unicode-aware identifier transformations.
package stringsx

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
)

// Diff keeps every occurrence in base not present in exclude.
func Diff(base, exclude []string) []string { return selectMembers(base, exclude, false) }

// Include keeps every occurrence in candidates present in base, in candidate order.
func Include(base, candidates []string) []string { return selectMembers(candidates, base, true) }

func selectMembers(values, set []string, match bool) []string {
	known := make(map[string]bool, len(set))
	for _, s := range set {
		known[s] = true
	}
	var out []string
	for _, s := range values {
		if known[s] == match {
			out = append(out, s)
		}
	}
	return out
}

// Unique keeps the first occurrence of each string, including the empty string.
func Unique(values []string) []string { return unique(values, false) }

// UniqueTrimmed trims Unicode whitespace, skips empty strings and keeps first
// occurrences. Empty output is nil. Comparison is case-sensitive.
func UniqueTrimmed(values []string) []string { return unique(values, true) }

func unique(values []string, trim bool) []string {
	seen := make(map[string]bool, len(values))
	var out []string
	for _, s := range values {
		if trim {
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// FrequencySort returns distinct values by decreasing frequency, breaking ties
// by first occurrence. No collection operation mutates the input.
func FrequencySort(values []string) []string {
	count := make(map[string]int)
	var out []string
	for _, s := range values {
		if count[s] == 0 {
			out = append(out, s)
		}
		count[s]++
	}
	slices.SortStableFunc(out, func(a, b string) int { return cmp.Compare(count[b], count[a]) })
	return out
}

// Reverse reverses Unicode code points, not grapheme clusters.
func Reverse(s string) string {
	r := []rune(s)
	slices.Reverse(r)
	return string(r)
}

// SnakeCase joins lowercased words with underscores.
func SnakeCase(s string) string { return strings.Join(words(s), "_") }

// PascalCase capitalizes the first letter of each normalized word.
func PascalCase(s string) string { return camel(s, 0) }

// CamelCase leaves the first normalized word lowercase.
func CamelCase(s string) string { return camel(s, 1) }

func camel(s string, start int) string {
	parts := words(s)
	for i := start; i < len(parts); i++ {
		r := []rune(parts[i])
		r[0] = unicode.ToUpper(r[0])
		parts[i] = string(r)
	}
	return strings.Join(parts, "")
}

func words(s string) []string {
	var result []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) }) {
		r := []rune(part)
		start := 0
		for i := 1; i < len(r); i++ {
			if !unicode.IsUpper(r[i]) {
				continue
			}
			// Split fooBar, v2API and HTTPServer before their final word.
			// Combining marks stay attached to the preceding base rune.
			prev, next := i-1, i+1
			for prev >= 0 && unicode.IsMark(r[prev]) {
				prev--
			}
			for next < len(r) && unicode.IsMark(r[next]) {
				next++
			}
			if prev < 0 {
				continue
			}
			if unicode.IsLower(r[prev]) || unicode.IsDigit(r[prev]) || unicode.IsUpper(r[prev]) && next < len(r) && unicode.IsLower(r[next]) {
				result = append(result, strings.ToLower(string(r[start:i])))
				start = i
			}
		}
		result = append(result, strings.ToLower(string(r[start:])))
	}
	return result
}
