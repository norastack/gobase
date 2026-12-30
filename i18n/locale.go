package i18n

import (
	"strconv"
	"strings"
)

func normalize(s string) string {
	if len(s) < 2 || len(s) > 63 {
		return ""
	}
	for i, part := range strings.Split(s, "-") {
		if (i == 0 && len(part) < 2) || len(part) == 0 || len(part) > 8 {
			return ""
		}
		for _, r := range part {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9' {
				continue
			}
			return ""
		}
	}
	return strings.ToLower(s)
}

func parent(tag string) string {
	if i := strings.LastIndexByte(tag, '-'); i >= 0 {
		return tag[:i]
	}
	return ""
}

// quality returns thousandths of a unit, or -1 for malformed weights.
func quality(param string) int {
	k, v, ok := strings.Cut(strings.TrimSpace(param), "=")
	if !ok || !strings.EqualFold(k, "q") {
		return -1
	}
	n, frac, _ := strings.Cut(v, ".")
	if n != "0" && n != "1" || len(frac) > 3 {
		return -1
	}
	for _, r := range frac {
		if r < '0' || r > '9' {
			return -1
		}
	}
	f, _ := strconv.Atoi(frac + strings.Repeat("0", 3-len(frac)))
	if n == "1" {
		if f != 0 {
			return -1
		}
		return 1000
	}
	return f
}

// Negotiate selects a normalized supported locale from Accept-Language.
// It prefers specific ranges over wildcard weights per locale, then higher
// quality and earlier ranges. It uses the default for absent, oversize or
// entirely invalid headers. A valid header with no match returns "",false.
func (c *Catalog) Negotiate(header string) (string, bool) {
	if len(header) > 8192 {
		return c.base, true
	}
	type preference struct {
		tag, fallback string
		q             int
	}
	var prefs []preference
	for item := range strings.SplitSeq(header, ",") {
		tag, p, ok := strings.Cut(strings.TrimSpace(item), ";")
		tag = strings.TrimSpace(tag)
		q := 1000
		if ok {
			q = quality(p)
		}
		if tag != "*" {
			tag = normalize(tag)
		}
		if tag != "" && q >= 0 {
			p := preference{tag: tag, q: q}
			if q > 0 && c.messages[tag] == nil {
				for ancestor := parent(tag); ancestor != ""; ancestor = parent(ancestor) {
					if c.messages[ancestor] != nil {
						p.fallback = ancestor
						break
					}
				}
			}
			prefs = append(prefs, p)
		}
	}
	if len(prefs) == 0 {
		return c.base, true
	}
	var best string
	var bestQ, bestIndex int
	for _, tag := range c.order {
		rank, q, index := -1, 0, 0
		for i, p := range prefs {
			r := -1
			switch {
			case p.tag == "*":
				r = 0
			case tag == p.tag || strings.HasPrefix(tag, p.tag+"-"):
				r = len(p.tag) + 1
			case p.fallback == tag:
				r = 1
			}
			if r > rank || r == rank && r >= 0 && p.q > q {
				rank, q, index = r, p.q, i
			}
		}
		if q > 0 && (q > bestQ || q == bestQ && (index < bestIndex || index == bestIndex && tag == c.base)) {
			best, bestQ, bestIndex = tag, q, index
		}
	}
	return best, best != ""
}
