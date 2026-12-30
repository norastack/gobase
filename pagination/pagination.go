// Package pagination converts one-based page numbers to bounded SQL windows.
package pagination

import (
	"errors"
	"math"
)

var (
	ErrBounds   = errors.New("pagination: require 1 <= fallback <= max")
	ErrPage     = errors.New("pagination: page must be positive")
	ErrSize     = errors.New("pagination: size outside allowed range")
	ErrOverflow = errors.New("pagination: window cannot be represented")
)

// Window converts a one-based page and optional size to a zero-based offset
// and limit. A size of zero selects fallback. Invalid input never means
// unlimited results. On error both output values are zero and must be ignored.
func Window(page, size, fallback, max int64) (offset, limit int64, err error) {
	switch {
	case fallback < 1 || fallback > max:
		return 0, 0, ErrBounds
	case page < 1:
		return 0, 0, ErrPage
	case size < 0 || size > max:
		return 0, 0, ErrSize
	case size == 0:
		size = fallback
	}
	if page-1 > math.MaxInt64/size {
		return 0, 0, ErrOverflow
	}
	return (page - 1) * size, size, nil
}

// WindowInt applies Window and checks both values fit the target's native int.
func WindowInt(page, size, fallback, max int64) (offset, limit int, err error) {
	off, n, err := Window(page, size, fallback, max)
	if err != nil {
		return 0, 0, err
	}
	if off > math.MaxInt || n > math.MaxInt {
		return 0, 0, ErrOverflow
	}
	return int(off), int(n), nil
}
