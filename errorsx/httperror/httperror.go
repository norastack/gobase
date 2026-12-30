// Package httperror converts classified errors to safe HTTP responses before
// headers are committed. Neither causes nor unapproved reasons are serialized.
package httperror

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/norastack/gobase/errorsx"
)

var (
	ErrEntry   = errors.New("httperror: invalid or duplicate public entry")
	ErrNoError = errors.New("httperror: nil error")
)

// Entry explicitly permits a reason to appear on the wire for one Kind.
// Message must be reviewed static text, optionally from a trusted catalog.
type Entry struct {
	Kind    errorsx.Kind
	Reason  string
	Message string
}

type key struct {
	kind   errorsx.Kind
	reason string
}

// Mapper is immutable. Its zero value uses only category names and status text.
type Mapper struct{ public map[key]string }

// New snapshots a list of approved public messages. Internal and unknown
// errors always use a generic response.
func New(entries ...Entry) (*Mapper, error) {
	m := &Mapper{public: make(map[key]string)}
	for _, e := range entries {
		k := key{e.Kind, e.Reason}
		if status(e.Kind) == http.StatusInternalServerError || !errorsx.ValidReason(e.Reason) ||
			!utf8.ValidString(e.Message) || strings.TrimSpace(e.Message) == "" || m.public[k] != "" {
			return nil, ErrEntry
		}
		m.public[k] = e.Message
	}
	return m, nil
}

// Response holds a status for the HTTP writer and a JSON body.
type Response struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Map returns a safe response. Nil means no error and produces a zero
// Response. Map the primary failure before joining cleanup diagnostics.
func (m Mapper) Map(err error) Response {
	if err == nil {
		return Response{}
	}
	e, _ := errorsx.Lookup(err)
	s := status(e.Kind())
	code := e.Kind().String()
	if s == http.StatusInternalServerError {
		code = errorsx.Internal.String()
	}
	r := Response{Status: s, Code: code, Message: http.StatusText(s)}
	if text, ok := m.public[key{e.Kind(), e.Reason()}]; ok {
		r.Code, r.Message = e.Reason(), text
	}
	return r
}

// Write writes one JSON response. Call only on an uncommitted ResponseWriter.
// An I/O error after WriteHeader cannot be turned into a second response.
func (m Mapper) Write(w http.ResponseWriter, err error) error {
	if err == nil {
		return ErrNoError
	}
	r := m.Map(err)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Del("Content-Length")
	w.WriteHeader(r.Status)
	return json.NewEncoder(w).Encode(r)
}

func status(kind errorsx.Kind) int {
	switch kind {
	case errorsx.InvalidArgument:
		return http.StatusBadRequest
	case errorsx.Unauthenticated:
		return http.StatusUnauthorized
	case errorsx.PermissionDenied:
		return http.StatusForbidden
	case errorsx.NotFound:
		return http.StatusNotFound
	case errorsx.AlreadyExists, errorsx.Conflict:
		return http.StatusConflict
	case errorsx.FailedPrecondition:
		return http.StatusPreconditionFailed
	case errorsx.ResourceExhausted:
		return http.StatusTooManyRequests
	case errorsx.Canceled:
		return http.StatusRequestTimeout
	case errorsx.DeadlineExceeded:
		return http.StatusGatewayTimeout
	case errorsx.Unavailable:
		return http.StatusServiceUnavailable
	case errorsx.Unimplemented:
		return http.StatusNotImplemented
	default:
		return http.StatusInternalServerError
	}
}
