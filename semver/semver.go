// Package semver validates complete Go module version tags and selects
// compatible versions by semantic precedence using golang.org/x/mod/semver.
package semver

import (
	"errors"
	"strings"

	mod "golang.org/x/mod/semver"
)

var (
	ErrInvalid    = errors.New("semver: invalid full Go version tag")
	ErrConstraint = errors.New("semver: invalid constraints")
	ErrNoMatch    = errors.New("semver: no matching version")
)

// Version is an immutable, complete vMAJOR.MINOR.PATCH tag. Its zero value
// represents no version. Parse retains prerelease and build metadata.
type Version struct{ tag string }

// Parse rejects bare versions, partial versions, whitespace and leading zeroes.
func Parse(tag string) (Version, error) {
	if !mod.IsValid(tag) {
		return Version{}, ErrInvalid
	}
	core, _, _ := strings.Cut(tag, "-")
	core, _, _ = strings.Cut(core, "+")
	if strings.Count(core, ".") != 2 {
		return Version{}, ErrInvalid
	}
	return Version{tag: tag}, nil
}

// String returns the original tag.
func (v Version) String() string { return v.tag }

// Major returns the v-prefixed major version, such as v2.
func (v Version) Major() string { return mod.Major(v.tag) }

// Prerelease returns the prerelease suffix including its dash, or empty.
func (v Version) Prerelease() string { return mod.Prerelease(v.tag) }

// Build returns the build suffix including its plus sign, or empty.
func (v Version) Build() string { return mod.Build(v.tag) }

// Compare checks both complete tags and returns -1, 0 or 1. Build metadata
// does not affect precedence.
func Compare(a, b string) (int, error) {
	if _, err := Parse(a); err != nil {
		return 0, err
	}
	if _, err := Parse(b); err != nil {
		return 0, err
	}
	return mod.Compare(a, b), nil
}

// Constraints restricts version selection. The zero value allows all stable
// tags. Bounds, when provided, are complete tags. Major is empty or e.g. v2.
type Constraints struct {
	Major           string
	Min             string // Inclusive.
	Max             string // Exclusive.
	AllowPrerelease bool
}

// Validate checks the major selector and bounds independently of candidates.
func (c Constraints) Validate() error {
	if c.Major != "" && mod.Major(c.Major) != c.Major {
		return ErrConstraint
	}
	for _, bound := range []string{c.Min, c.Max} {
		if bound != "" {
			if _, err := Parse(bound); err != nil {
				return ErrConstraint
			}
		}
	}
	if c.Min != "" && c.Max != "" && mod.Compare(c.Min, c.Max) >= 0 {
		return ErrConstraint
	}
	return nil
}

func (c Constraints) matches(v Version) bool {
	return (c.Major == "" || v.Major() == c.Major) &&
		(c.AllowPrerelease || v.Prerelease() == "") &&
		(c.Min == "" || mod.Compare(v.tag, c.Min) >= 0) &&
		(c.Max == "" || mod.Compare(v.tag, c.Max) < 0)
}

// Filter checks every input, retaining order and duplicates. Invalid input
// rejects the entire operation, even when a constraint would exclude that tag.
// No matches returns a nil slice and nil error.
func Filter(tags []string, c Constraints) ([]Version, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var out []Version
	for _, tag := range tags {
		v, err := Parse(tag)
		if err != nil {
			return nil, err
		}
		if c.matches(v) {
			out = append(out, v)
		}
	}
	return out, nil
}

// Highest returns the first tag having the highest matching precedence.
func Highest(tags []string, c Constraints) (Version, error) {
	candidates, err := Filter(tags, c)
	if err != nil {
		return Version{}, err
	}
	if len(candidates) == 0 {
		return Version{}, ErrNoMatch
	}
	best := candidates[0]
	for _, v := range candidates[1:] {
		if mod.Compare(v.tag, best.tag) > 0 {
			best = v
		}
	}
	return best, nil
}
