// Package authz evaluates namespace-local role and direct grants against
// immutable snapshots. It performs neither authentication nor policy storage.
package authz

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/norastack/gobase/internal/ctxcheck"
)

var (
	ErrRequest     = errors.New("authz: invalid request")
	ErrPolicy      = errors.New("authz: invalid policy")
	ErrVersion     = errors.New("authz: stale or inconsistent policy version")
	ErrUnavailable = errors.New("authz: policy unavailable")
)

// Request contains a verified subject and resolved resource. An empty Name
// identifies a collection operation. Values are opaque and case-sensitive.
type Request struct{ Subject, Namespace, Kind, Name, Action string }

// Decision grants permission only when Allowed is true and the error is nil.
type Decision struct {
	Allowed               bool
	Reason, PolicyVersion string
}

const (
	ReasonAllow   = "allow"
	ReasonDeny    = "deny"
	ReasonNoMatch = "no_match"
)

// Evaluator is the read-only interface for consumers.
type Evaluator interface {
	Decide(context.Context, Request) (Decision, error)
}

// Binding assigns a subject to a role within exactly one namespace.
type Binding struct{ Namespace, Subject, Role string }

// Effect is mandatory. Any matching Deny takes precedence over all grants.
type Effect string

const (
	Allow Effect = "allow"
	Deny  Effect = "deny"
)

// Rule targets exactly one Subject or Role. Only Kind, Name and Action can
// contain the full-field wildcard "*". Empty Name matches only collections.
type Rule struct {
	Namespace, Subject, Role string
	Kind, Name, Action       string
	Effect                   Effect
}

// Policy is a complete, monotonically versioned snapshot. An empty set of
// rules denies every request. Input slices are copied before publication.
type Policy struct {
	Version  uint64
	Bindings []Binding
	Rules    []Rule
}

type actor struct{ namespace, subject, role string }
type snapshot struct {
	policy Policy
	roles  map[actor][]string
	rules  map[actor][]Rule
}

// Engine supports concurrent readers and atomic whole-policy replacement.
type Engine struct{ current atomic.Pointer[snapshot] }

func valid(s string) bool {
	return s != "" && !strings.Contains(s, "*") && strings.TrimSpace(s) == s && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func pattern(s string) bool { return s == "*" || valid(s) }

func compile(p Policy) (*snapshot, error) {
	if p.Version == 0 {
		return nil, ErrPolicy
	}
	p.Bindings = slices.Clone(p.Bindings)
	p.Rules = slices.Clone(p.Rules)
	s := &snapshot{policy: p, roles: make(map[actor][]string), rules: make(map[actor][]Rule)}
	for _, b := range p.Bindings {
		if !valid(b.Namespace) || !valid(b.Subject) || !valid(b.Role) {
			return nil, ErrPolicy
		}
		k := actor{namespace: b.Namespace, subject: b.Subject}
		s.roles[k] = append(s.roles[k], b.Role)
	}
	for _, r := range p.Rules {
		if !valid(r.Namespace) || (r.Subject == "") == (r.Role == "") ||
			r.Subject != "" && !valid(r.Subject) || r.Role != "" && !valid(r.Role) ||
			!pattern(r.Kind) || !pattern(r.Action) || r.Name != "" && !pattern(r.Name) ||
			r.Effect != Allow && r.Effect != Deny {
			return nil, ErrPolicy
		}
		k := actor{r.Namespace, r.Subject, r.Role}
		s.rules[k] = append(s.rules[k], r)
	}
	return s, nil
}

// New validates and publishes an initial policy without launching background work.
func New(p Policy) (*Engine, error) {
	e := &Engine{}
	if err := e.Update(p); err != nil {
		return nil, err
	}
	return e, nil
}

// Update installs a strictly newer policy. Concurrent stale writes fail.
func (e *Engine) Update(p Policy) error {
	s, err := compile(p)
	if err != nil {
		return err
	}
	for {
		prev := e.current.Load()
		if prev != nil && prev.policy.Version >= p.Version {
			return ErrVersion
		}
		if e.current.CompareAndSwap(prev, s) {
			return nil
		}
	}
}

func matches(pattern, value string) bool { return pattern == "*" || pattern == value }

func (s *snapshot) evaluate(q Request) Decision {
	direct := actor{namespace: q.Namespace, subject: q.Subject}
	d := Decision{Reason: ReasonNoMatch, PolicyVersion: strconv.FormatUint(s.policy.Version, 10)}
	denied := func(k actor) bool {
		for _, r := range s.rules[k] {
			if !matches(r.Kind, q.Kind) || !matches(r.Name, q.Name) || !matches(r.Action, q.Action) {
				continue
			}
			if r.Effect == Deny {
				d.Allowed = false
				d.Reason = ReasonDeny
				return true
			}
			d.Allowed = true
			d.Reason = ReasonAllow
		}
		return false
	}
	if !denied(direct) {
		for _, role := range s.roles[direct] {
			if denied(actor{namespace: q.Namespace, role: role}) {
				break
			}
		}
	}
	return d
}

// Decide evaluates the request against a single snapshot.
func (e *Engine) Decide(ctx context.Context, q Request) (Decision, error) {
	return e.DecideAtLeast(ctx, q, 0)
}

// DecideAtLeast rejects decisions older than a trusted committed version.
func (e *Engine) DecideAtLeast(ctx context.Context, q Request, minVersion uint64) (Decision, error) {
	return decide(ctx, e.current.Load(), q, minVersion)
}

func decide(ctx context.Context, s *snapshot, q Request, minVersion uint64) (Decision, error) {
	if err := ctxcheck.Err(ctx); err != nil {
		return Decision{}, err
	}
	if !valid(q.Subject) || !valid(q.Namespace) || !valid(q.Kind) || !valid(q.Action) || q.Name != "" && !valid(q.Name) {
		return Decision{}, ErrRequest
	}
	if s == nil {
		return Decision{}, ErrUnavailable
	}
	if s.policy.Version < minVersion {
		return Decision{}, ErrVersion
	}
	d := s.evaluate(q)
	if err := ctxcheck.Err(ctx); err != nil {
		return Decision{}, err
	}
	return d, nil
}
