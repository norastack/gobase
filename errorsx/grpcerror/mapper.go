// Package grpcerror maps classified errors and gRPC status errors through
// explicit, immutable public reason tables. Raw messages never cross the map.
package grpcerror

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/norastack/gobase/errorsx"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// ErrEntry indicates an invalid domain or public mapping.
var ErrEntry = errors.New("grpcerror: invalid or duplicate entry")

var (
	reasonPattern = regexp.MustCompile("^[A-Z][A-Z0-9_]+[A-Z0-9]$")
	labelPattern  = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
)

// Entry maps a local identifier to a reviewed message and ErrorInfo reason.
// WireReason defaults to Reason if the latter already follows UPPER_SNAKE_CASE.
type Entry struct {
	Kind                        errorsx.Kind
	Reason, WireReason, Message string
}

// Mapper is safe for concurrent use. The zero value emits categories only.
type Mapper struct {
	domain           string
	byReason, byWire map[string]Entry
}

// New validates a DNS-style domain and a one-to-one reason table.
func New(domain string, entries ...Entry) (*Mapper, error) {
	if len(domain) > 253 {
		return nil, ErrEntry
	}
	for label := range strings.SplitSeq(domain, ".") {
		if !labelPattern.MatchString(label) {
			return nil, ErrEntry
		}
	}
	m := &Mapper{domain: domain, byReason: make(map[string]Entry), byWire: make(map[string]Entry)}
	for _, e := range entries {
		if e.WireReason == "" {
			e.WireReason = e.Reason
		}
		if wireCode(e.Kind) == codes.Internal || !errorsx.ValidReason(e.Reason) ||
			len(e.WireReason) > 63 || !reasonPattern.MatchString(e.WireReason) ||
			strings.TrimSpace(e.Message) == "" || !utf8.ValidString(e.Message) ||
			m.byReason[e.Reason].Reason != "" || m.byWire[e.WireReason].Reason != "" {
			return nil, ErrEntry
		}
		m.byReason[e.Reason], m.byWire[e.WireReason] = e, e
	}
	return m, nil
}

// Encode converts the primary application error into a fresh status. An
// unclassified error, even an arbitrary status, becomes a fixed Internal.
func (m Mapper) Encode(err error) error {
	if err == nil {
		return nil
	}
	e, _ := errorsx.Lookup(err)
	code := wireCode(e.Kind())
	if code == codes.Internal {
		return status.Error(codes.Internal, "Internal")
	}
	entry, ok := m.byReason[e.Reason()]
	if !ok || entry.Kind != e.Kind() {
		return status.Error(code, code.String())
	}
	s, addErr := status.New(code, entry.Message).WithDetails(&errdetails.ErrorInfo{Reason: entry.WireReason, Domain: m.domain})
	if addErr != nil {
		return status.Error(codes.Internal, "Internal")
	}
	return s.Err()
}

// Decode classifies a remote failure without trusting the status message
// or metadata. Unknown, mismatched or ambiguous details never supply the
// reason. The original status remains accessible through errors.As.
func (m Mapper) Decode(err error) error {
	if err == nil {
		return nil
	}
	var remote interface{ GRPCStatus() *status.Status }
	if !errors.As(err, &remote) {
		return errorsx.WrapKind(errorsx.Internal, err)
	}
	s := remote.GRPCStatus()
	if s == nil {
		return errorsx.WrapKind(errorsx.Internal, err)
	}
	kind := localKind(s.Code())
	// Inspect the original Any list before decoding. Details() turns
	// malformed payloads into errors and can hide a second ErrorInfo.
	details := s.Proto().GetDetails()
	var info errdetails.ErrorInfo
	if len(details) == 1 && details[0] != nil && details[0].UnmarshalTo(&info) == nil && info.Domain == m.domain {
		if entry, ok := m.byWire[info.Reason]; ok && entry.Kind == kind {
			return errorsx.Wrap(kind, entry.Reason, err)
		}
	}
	return errorsx.WrapKind(kind, err)
}

var codesByKind = map[errorsx.Kind]codes.Code{
	errorsx.InvalidArgument:    codes.InvalidArgument,
	errorsx.Unauthenticated:    codes.Unauthenticated,
	errorsx.PermissionDenied:   codes.PermissionDenied,
	errorsx.NotFound:           codes.NotFound,
	errorsx.AlreadyExists:      codes.AlreadyExists,
	errorsx.Conflict:           codes.Aborted,
	errorsx.FailedPrecondition: codes.FailedPrecondition,
	errorsx.ResourceExhausted:  codes.ResourceExhausted,
	errorsx.Canceled:           codes.Canceled,
	errorsx.DeadlineExceeded:   codes.DeadlineExceeded,
	errorsx.Unavailable:        codes.Unavailable,
	errorsx.Unimplemented:      codes.Unimplemented,
}

func wireCode(k errorsx.Kind) codes.Code {
	if c, ok := codesByKind[k]; ok {
		return c
	}
	return codes.Internal
}

func localKind(c codes.Code) errorsx.Kind {
	for k, v := range codesByKind {
		if c == v {
			return k
		}
	}
	return errorsx.Internal
}
