package authn

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/norastack/gobase/internal/ctxcheck"
)

type revocationKey struct{ issuer, purpose, id string }

// MemoryRevocations is a bounded, process-local store. Entries are lost on
// restart. When full, it evicts expired entries only and rejects excess writes.
type MemoryRevocations struct {
	mu      sync.Mutex
	entries map[revocationKey]time.Time
	limit   int
	now     func() time.Time
}

// NewMemoryRevocations uses time.Now when now is nil. A custom clock must be
// safe to call concurrently and agree with the clock used for verification.
func NewMemoryRevocations(limit int, now func() time.Time) (*MemoryRevocations, error) {
	if limit <= 0 {
		return nil, errors.New("authn: capacity must be positive")
	}
	if now == nil {
		now = time.Now
	}
	return &MemoryRevocations{entries: make(map[revocationKey]time.Time), limit: limit, now: now}, nil
}

// Revoked looks up a verified token identifier.
func (m *MemoryRevocations) Revoked(ctx context.Context, issuer, purpose, id string) (bool, error) {
	if err := ctxcheck.Err(ctx); err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctxcheck.Err(ctx); err != nil {
		return false, err
	}
	if issuer == "" || purpose == "" || id == "" {
		return false, ErrInvalid
	}
	key := revocationKey{issuer, purpose, id}
	until, found := m.entries[key]
	if !found {
		return false, nil
	}
	now := m.now()
	if err := ctxcheck.Err(ctx); err != nil {
		return false, err
	}
	if !now.Before(until) {
		delete(m.entries, key)
		return false, nil
	}
	return true, nil
}

// Revoke records a token identifier until expiration. Repeated calls are safe.
func (m *MemoryRevocations) Revoke(ctx context.Context, issuer, purpose, id string, until time.Time) error {
	if err := ctxcheck.Err(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctxcheck.Err(ctx); err != nil {
		return err
	}
	if issuer == "" || purpose == "" || id == "" || until.IsZero() {
		return ErrInvalid
	}
	now := m.now()
	if err := ctxcheck.Err(ctx); err != nil {
		return err
	}
	key := revocationKey{issuer, purpose, id}
	old, found := m.entries[key]
	if !now.Before(until) || !old.Before(until) {
		return nil
	}
	if !found && len(m.entries) >= m.limit {
		for k, t := range m.entries {
			if err := ctxcheck.Err(ctx); err != nil {
				return err
			}
			if !now.Before(t) {
				delete(m.entries, k)
			}
		}
		if err := ctxcheck.Err(ctx); err != nil {
			return err
		}
		if len(m.entries) >= m.limit {
			return ErrUnavailable
		}
	}
	m.entries[key] = until
	return nil
}
