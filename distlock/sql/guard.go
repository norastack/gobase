package sqllease

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/norastack/gobase/distlock"
)

// Lease can check ownership in the same transaction as protected SQL writes.
type Lease struct {
	lease   *distlock.Lease
	guarded func(context.Context, func(*sql.Tx) error) error
}

type binding struct {
	*Backend
	lease *Lease
}

func (b *binding) Claim(ctx context.Context, key, holder string, ttl time.Duration) (bool, error) {
	ok, err := b.Backend.Claim(ctx, key, holder, ttl)
	if ok && err == nil {
		b.lease.guarded = func(ctx context.Context, fn func(*sql.Tx) error) error {
			return b.within(ctx, b.lease, key, holder, fn)
		}
	}
	return ok, err
}

// Acquire attempts once and binds this acquisition to the protected SQL path.
func (b *Backend) Acquire(ctx context.Context, key string, ttl time.Duration) (*Lease, error) {
	l := new(Lease)
	lease, err := distlock.Acquire(ctx, &binding{Backend: b, lease: l}, key, ttl)
	if err != nil {
		return nil, err
	}
	l.lease = lease
	return l, nil
}

// Done closes on loss or release.
func (l *Lease) Done() <-chan struct{} { return l.lease.Done() }

// Err returns the terminal loss cause, if any.
func (l *Lease) Err() error { return l.lease.Err() }

// Release stops renewal and attempts conditional removal.
func (l *Lease) Release(ctx context.Context) error { return l.lease.Release(ctx) }

// WithinTx serializes a short SQL operation with takeover on the same database.
// The callback must use only tx, must not commit it or issue DDL, and must not
// perform external side effects. It also blocks renewal, so finish well before TTL.
// Commit uncertainty must be resolved by the application, without automatic retry.
func (l *Lease) WithinTx(ctx context.Context, fn func(*sql.Tx) error) error {
	if l == nil || l.guarded == nil || ctx == nil || fn == nil {
		return distlock.ErrInvalid
	}
	err := l.guarded(ctx, fn)
	if errors.Is(err, distlock.ErrLost) {
		l.lease.Invalidate()
	}
	return err
}

func (b *Backend) within(ctx context.Context, l *Lease, key, holder string, fn func(*sql.Tx) error) (err error) {
	if !l.active() {
		return distlock.ErrLost
	}
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { err = rollback(tx, err) }()
	var one int
	if err = tx.QueryRowContext(ctx, b.lock, key).Scan(&one); errors.Is(err, sql.ErrNoRows) {
		return distlock.ErrLost
	}
	if err != nil {
		return err
	}
	verify := func() error {
		if !l.active() {
			return distlock.ErrLost
		}
		err := tx.QueryRowContext(ctx, b.owns, key, holder).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return distlock.ErrLost
		}
		return err
	}
	if err = verify(); err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		return err
	}
	if err = verify(); err != nil {
		return err
	}
	return tx.Commit()
}

func (l *Lease) active() bool {
	if l.Err() != nil {
		return false
	}
	select {
	case <-l.Done():
		return false
	default:
		return true
	}
}
