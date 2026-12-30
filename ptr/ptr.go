// Package ptr preserves the distinction between missing and present values.
// Clone is shallow. Use CloneBy for objects with mutable fields.
package ptr

import "reflect"

// To returns a pointer to a copy of v.
func To[T any](v T) *T { return &v }

// Get reports presence independently of the zero value.
func Get[T any](p *T) (value T, ok bool) {
	if p == nil {
		return value, false
	}
	return *p, true
}

// FromOr returns fallback only if p is absent.
func FromOr[T any](p *T, fallback T) T {
	if p == nil {
		return fallback
	}
	return *p
}

// Clone returns a shallow copy of the pointed-to value, preserving nil.
func Clone[T any](p *T) *T {
	if p == nil {
		return nil
	}
	return To(*p)
}

// CloneBy uses copyValue for non-nil inputs. The function must be non-nil
// when p is present and is responsible for copying nested mutable storage.
func CloneBy[T any](p *T, copyValue func(T) T) *T { return Map(p, copyValue) }

// Map transforms a present value. An absent input skips f and returns nil.
// The function must be non-nil when p is present.
func Map[T, U any](p *T, f func(T) U) *U {
	if p == nil {
		return nil
	}
	return To(f(*p))
}

// Equal compares presence and then the values using Go equality. An interface
// containing a non-comparable dynamic value compares unequal instead of panicking.
func Equal[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return reflect.ValueOf(a).Elem().Comparable() && reflect.ValueOf(b).Elem().Comparable() && *a == *b
}
