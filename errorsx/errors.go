// Package errorsx attaches a stable classification to a Go error chain.
// It never formats causes. Reasons are reviewed identifiers, not request data.
package errorsx

import "reflect"

// Kind is a transport-independent category.
type Kind uint8

const (
	Unknown Kind = iota
	InvalidArgument
	Unauthenticated
	PermissionDenied
	NotFound
	AlreadyExists
	Conflict
	FailedPrecondition
	ResourceExhausted
	Canceled
	DeadlineExceeded
	Unavailable
	Unimplemented
	Internal
)

var names = [...]string{
	"Unknown", "InvalidArgument", "Unauthenticated", "PermissionDenied",
	"NotFound", "AlreadyExists", "Conflict", "FailedPrecondition",
	"ResourceExhausted", "Canceled", "DeadlineExceeded", "Unavailable",
	"Unimplemented", "Internal",
}

func (k Kind) String() string {
	if int(k) >= len(names) {
		return names[Unknown]
	}
	return names[k]
}

// ValidReason reports whether reason fits the log code grammar. A valid
// identifier is not necessarily safe to publish. Use application constants.
func ValidReason(reason string) bool {
	if len(reason) == 0 || len(reason) > 64 || reason == "unknown" {
		return false
	}
	for i, c := range reason {
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' ||
			i > 0 && (c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			continue
		}
		return false
	}
	return true
}

// Error retains its original cause for errors.Is and errors.As.
// The zero value has no classification.
type Error struct {
	kind   Kind
	reason string
	cause  error
}

// New creates an immutable classification. Invalid kinds and reasons have
// no classification, and their LogCode is "unknown".
func New(kind Kind, reason string) *Error {
	if kind == Unknown || int(kind) >= len(names) || !ValidReason(reason) {
		return &Error{}
	}
	return &Error{kind: kind, reason: reason}
}

// Wrap classifies cause. A nil cause returns nil.
func Wrap(kind Kind, reason string, cause error) error {
	if cause == nil {
		return nil
	}
	e := New(kind, reason)
	e.cause = cause
	return e
}

// WrapKind classifies cause without assigning a business reason. Reason
// and LogCode return "unknown", which cannot match public reason tables.
// A nil cause returns nil.
func WrapKind(kind Kind, cause error) error {
	if cause == nil {
		return nil
	}
	if int(kind) >= len(names) {
		kind = Unknown
	}
	return &Error{kind: kind, reason: "unknown", cause: cause}
}

// Kind returns the category, or Unknown for a nil or unclassified error.
func (e *Error) Kind() Kind {
	if e == nil {
		return Unknown
	}
	return e.kind
}

// Reason returns the stable identifier, or "unknown".
func (e *Error) Reason() string {
	if e == nil || e.kind == Unknown {
		return "unknown"
	}
	return e.reason
}

// LogCode implements the structural log.CodedError contract.
func (e *Error) LogCode() string { return e.Reason() }

// Error returns only the public category, even if the cause contains secrets.
func (e *Error) Error() string { return e.Kind().String() }

// Unwrap exposes the original error for internal diagnostics.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

// Lookup visits concrete *Error values in pre-order, depth first, skipping
// typed nils and invalid classifications. It does not ask custom As methods
// to synthesize a class. Malformed cyclic chains have a bounded traversal.
func Lookup(err error) (found *Error, ok bool) {
	// A third-party Unwrap method can panic. Do not format that panic value.
	defer func() {
		if recover() != nil {
			found, ok = nil, false
		}
	}()
	stack := [][]error{{err}}
	for budget := 4096; len(stack) > 0 && budget > 0; budget-- {
		i := len(stack) - 1
		err = stack[i][0]
		if len(stack[i]) == 1 {
			stack = stack[:i]
		} else {
			stack[i] = stack[i][1:]
		}
		v := reflect.ValueOf(err)
		switch v.Kind() {
		case reflect.Invalid:
			continue
		case reflect.Chan, reflect.Func, reflect.Map, reflect.Pointer, reflect.Slice:
			if v.IsNil() {
				continue
			}
		}
		if e, ok := err.(*Error); ok && e.Kind() != Unknown {
			return e, true
		}
		switch u := err.(type) {
		case interface{ Unwrap() error }:
			stack = append(stack, []error{u.Unwrap()})
		case interface{ Unwrap() []error }:
			children := u.Unwrap()
			if len(children) > 0 {
				stack = append(stack, children)
			}
		}
	}
	return nil, false
}
