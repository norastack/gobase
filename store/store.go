// Package store defines tenant-scoped repository contracts and validates
// bounded queries without importing an ORM or a database driver.
package store

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/norastack/gobase/pagination"
)

var (
	ErrConfig   = errors.New("store: invalid model or column configuration")
	ErrTenant   = errors.New("store: missing or mismatched tenant")
	ErrKey      = errors.New("store: missing key")
	ErrFilter   = errors.New("store: invalid filter")
	ErrOrder    = errors.New("store: invalid order")
	ErrChanges  = errors.New("store: invalid changes")
	ErrNotFound = errors.New("store: record not found")
	ErrNoMatch  = errors.New("store: write affected no rows")
	ErrMultiple = errors.New("store: write affected multiple rows")
)

// Key restricts repository keys to built-in scalar types.
type Key interface {
	string | int | int8 | int16 | int32 | int64 | uint | uint8 | uint16 | uint32 | uint64
}

// Repository always takes the trusted tenant as its second argument.
// Writes target one nonzero key. Extra filters are ANDed with that key.
type Repository[T any, K Key] interface {
	Create(context.Context, string, *T) error
	Get(context.Context, string, K) (T, error)
	List(context.Context, string, Query) ([]T, int64, error)
	Update(context.Context, string, K, Changes, ...Filter) error
	Delete(context.Context, string, K, ...Filter) error
}

// Config uses exact database column names. The tenant and key cannot appear in
// any allowlist. The key is always available as a deterministic ordering column.
type Config struct {
	Tenant, ID                    string
	Filterable, Sortable, Mutable []string
	DefaultSize, MaxSize          int64
}

// Filter is a bound equality condition. Value must be a supported scalar.
type Filter struct {
	Column string
	Value  any
}

// Order sorts one allowed column in ascending order unless Desc is set.
type Order struct {
	Column string
	Desc   bool
}

// Query requests one page of rows matching all filters.
type Query struct {
	Where      []Filter
	Order      []Order
	Page, Size int64
}

// Changes lists explicit column replacements, including zero values.
type Changes map[string]any

// Plan is a validated, independent copy of a query and its native SQL window.
type Plan struct {
	Where         []Filter
	Order         []Order
	Offset, Limit int
}

// Policy is immutable after construction and safe for concurrent use.
type Policy struct {
	id                   string
	filter, sort, update map[string]bool
	fallback, max        int64
}

var identifier = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]*$")

// NewPolicy validates cfg and copies its allowlists.
func NewPolicy(cfg Config) (*Policy, error) {
	if !identifier.MatchString(cfg.ID) || !identifier.MatchString(cfg.Tenant) || strings.EqualFold(cfg.ID, cfg.Tenant) {
		return nil, ErrConfig
	}
	if _, _, err := pagination.WindowInt(1, 0, cfg.DefaultSize, cfg.MaxSize); err != nil {
		return nil, errors.Join(ErrConfig, err)
	}
	p := &Policy{id: cfg.ID, fallback: cfg.DefaultSize, max: cfg.MaxSize, filter: map[string]bool{}, sort: map[string]bool{}, update: map[string]bool{}}
	spellings := make(map[string]string)
	for _, group := range []struct {
		names   []string
		allowed map[string]bool
	}{
		{cfg.Filterable, p.filter}, {cfg.Sortable, p.sort}, {cfg.Mutable, p.update},
	} {
		for _, name := range group.names {
			folded := strings.ToLower(name)
			if !identifier.MatchString(name) || strings.EqualFold(name, cfg.ID) || strings.EqualFold(name, cfg.Tenant) || group.allowed[name] || spellings[folded] != "" && spellings[folded] != name {
				return nil, ErrConfig
			}
			spellings[folded] = name
			group.allowed[name] = true
		}
	}
	p.sort[cfg.ID] = true
	return p, nil
}

// Plan validates a query, appending the key as an ascending tie-breaker when absent.
func (p *Policy) Plan(q Query) (Plan, error) {
	if p == nil || p.id == "" {
		return Plan{}, ErrConfig
	}
	offset, limit, err := pagination.WindowInt(q.Page, q.Size, p.fallback, p.max)
	if err != nil {
		return Plan{}, err
	}
	if err = p.CheckFilters(q.Where); err != nil {
		return Plan{}, err
	}
	seen := make(map[string]bool)
	for _, o := range q.Order {
		if !p.sort[o.Column] || seen[o.Column] {
			return Plan{}, ErrOrder
		}
		seen[o.Column] = true
	}
	orders := slices.Clone(q.Order)
	if !seen[p.id] {
		orders = append(orders, Order{Column: p.id})
	}
	return Plan{Where: slices.Clone(q.Where), Order: orders, Offset: offset, Limit: limit}, nil
}

// CheckFilters rejects repeated, unlisted and non-scalar conditions.
func (p *Policy) CheckFilters(filters []Filter) error {
	if p == nil || p.id == "" {
		return ErrConfig
	}
	seen := make(map[string]bool)
	for _, f := range filters {
		if !p.filter[f.Column] || seen[f.Column] || !scalar(f.Value) {
			return ErrFilter
		}
		seen[f.Column] = true
	}
	return nil
}

// CheckChanges requires at least one mutable column and only scalar values.
func (p *Policy) CheckChanges(changes Changes) error {
	if p == nil || p.id == "" {
		return ErrConfig
	}
	if len(changes) == 0 {
		return ErrChanges
	}
	for name, v := range changes {
		if !p.update[name] || !scalar(v) {
			return ErrChanges
		}
	}
	return nil
}

// Exact types exclude expressions and user-defined methods that emit SQL.
func scalar(v any) bool {
	switch v.(type) {
	case string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, time.Time:
		return true
	}
	return false
}
