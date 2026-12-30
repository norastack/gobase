// Package validation runs explicitly declared field checks without reflecting
// on input or retaining rejected values. It returns sorted-by-declaration
// violations wrapped in an errorsx.InvalidArgument classification.
package validation

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/norastack/gobase/errorsx"
)

var (
	// ErrRule indicates an invalid declaration, not invalid user input.
	ErrRule = errors.New("validation: invalid or duplicate rule")
	// ErrField means a requested field has no configured rule.
	ErrField = errors.New("validation: unknown field")
)

// Issue holds reviewed identifiers only. Field paths use dots for nesting.
type Issue struct {
	Field string
	Rule  string
}

// Violations is an immutable list of failed checks, in declaration order.
// Use errors.As to retrieve it from a validation error.
type Violations struct{ issues []Issue }

func (v *Violations) Error() string { return "validation: invalid fields" }

// Issues returns a private copy. It never contains rejected values.
func (v *Violations) Issues() []Issue { return slices.Clone(v.issues) }

func (i Issue) valid() bool {
	if len(i.Field) == 0 || len(i.Field) > 256 || !errorsx.ValidReason(i.Rule) {
		return false
	}
	for field := range strings.SplitSeq(i.Field, ".") {
		if !errorsx.ValidReason(field) && field != "unknown" {
			return false
		}
	}
	return true
}

// Check describes a single result. Use constant field and rule names.
type Check struct {
	Field string
	Rule  string
	OK    bool
}

// Required checks presence only. A pointer to false or zero is present.
func Required[T any](field string, value *T) Check {
	return Check{field, "Required", value != nil}
}

// NonBlank rejects empty strings and Unicode whitespace.
func NonBlank(field, value string) Check {
	return Check{field, "NonBlank", strings.TrimSpace(value) != ""}
}

// Length counts Unicode code points and rejects malformed UTF-8.
// Invalid bounds produce ErrRule from Validate.
func Length(field, value string, low, high int) Check {
	if low < 0 || high < low {
		return Check{}
	}
	size := utf8.RuneCountInString(value)
	return Check{field, "Length", utf8.ValidString(value) && low <= size && size <= high}
}

// Range checks inclusive numeric bounds. Invalid bounds produce ErrRule
// from Validate. A NaN value never satisfies the range.
func Range[T interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~float32 | ~float64
}](field string, value, low, high T) Check {
	if !(low <= high) {
		return Check{}
	}
	return Check{field, "Range", low <= value && value <= high}
}

// Validate collects all failed checks. Invalid and duplicate declarations
// return ErrRule without publishing any issue.
func Validate(checks ...Check) error {
	seen := make(map[Issue]bool, len(checks))
	var issues []Issue
	for _, c := range checks {
		i := Issue{c.Field, c.Rule}
		if !i.valid() || seen[i] {
			return ErrRule
		}
		seen[i] = true
		if !c.OK {
			issues = append(issues, i)
		}
	}
	return result(issues)
}

func result(issues []Issue) error {
	if len(issues) == 0 {
		return nil
	}
	return errorsx.Wrap(errorsx.InvalidArgument, "InvalidArgument.Validation", &Violations{issues})
}

// Rule describes a typed predicate over one request, including cross-field
// constraints. Predicates must be safe for concurrent use.
type Rule[T any] struct {
	Field string
	Name  string
	Valid func(T) bool
}

// Validator is an immutable set of typed rules. Construct it with New.
type Validator[T any] struct {
	rules  []Rule[T]
	fields map[string]bool
}

// New rejects empty rule sets, nil predicates and duplicate field/rule pairs.
func New[T any](rules ...Rule[T]) (*Validator[T], error) {
	if len(rules) == 0 {
		return nil, ErrRule
	}
	v := &Validator[T]{rules: slices.Clone(rules), fields: make(map[string]bool)}
	seen := make(map[Issue]bool)
	for _, r := range rules {
		i := Issue{r.Field, r.Name}
		if !i.valid() || seen[i] || r.Valid == nil {
			return nil, ErrRule
		}
		seen[i] = true
		v.fields[r.Field] = true
	}
	return v, nil
}

// Validate applies all rules unless specific field paths are requested.
// Unknown fields fail before any predicate runs. Repeated selections do not
// repeat a rule or change declaration order.
func (v *Validator[T]) Validate(value T, fields ...string) error {
	if v == nil || len(v.rules) == 0 {
		return ErrRule
	}
	selected := make(map[string]bool, len(fields))
	for _, field := range fields {
		if !v.fields[field] {
			return ErrField
		}
		selected[field] = true
	}
	var issues []Issue
	for _, rule := range v.rules {
		if (len(selected) == 0 || selected[rule.Field]) && !rule.Valid(value) {
			issues = append(issues, Issue{rule.Field, rule.Name})
		}
	}
	return result(issues)
}
