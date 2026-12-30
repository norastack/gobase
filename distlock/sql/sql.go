// Package sqllease implements distlock on PostgreSQL and MySQL using row
// locks and server time. Run Migrate explicitly before acquiring a lease.
package sqllease

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/norastack/gobase/distlock"
)

// Dialect selects the SQL syntax and server clock.
type Dialect string

const (
	Postgres Dialect = "postgres"
	MySQL    Dialect = "mysql"
)

// Backend borrows a database with transactions and row locks.
type Backend struct {
	db                                          *sql.DB
	ddl, insert, lock, claim, renew, drop, owns string
}

// New prepares static SQL for the selected dialect. It never changes the schema.
func New(db *sql.DB, dialect Dialect) (*Backend, error) {
	if db == nil {
		return nil, distlock.ErrInvalid
	}
	b := &Backend{db: db}
	var now, first, second, third string
	switch dialect {
	case Postgres:
		b.ddl = `CREATE TABLE IF NOT EXISTS gobase_leases (
            resource VARCHAR(200) COLLATE "C" PRIMARY KEY,
            holder VARCHAR(64) COLLATE "C" NOT NULL,
            expires_ms BIGINT NOT NULL)`
		b.insert = "INSERT INTO gobase_leases (resource,holder,expires_ms) VALUES ($1,'',0) ON CONFLICT (resource) DO NOTHING"
		now = "floor(extract(epoch from clock_timestamp()) * 1000)::bigint"
		first, second, third = "$1", "$2", "$3"
	case MySQL:
		b.ddl = `CREATE TABLE IF NOT EXISTS gobase_leases (
            resource VARBINARY(200) PRIMARY KEY,
            holder VARBINARY(64) NOT NULL,
            expires_ms BIGINT NOT NULL) ENGINE=InnoDB`
		b.insert = "INSERT INTO gobase_leases (resource,holder,expires_ms) VALUES (?,'',0) ON DUPLICATE KEY UPDATE resource=resource"
		now = "CAST(UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000 AS SIGNED)"
		first, second, third = "?", "?", "?"
	default:
		return nil, distlock.ErrInvalid
	}
	b.lock = "SELECT 1 FROM gobase_leases WHERE resource=" + first + " FOR UPDATE"
	b.claim = "UPDATE gobase_leases SET holder=" + first + ", expires_ms=" + now + "+" + second + " WHERE resource=" + third + " AND expires_ms<=" + now
	b.renew = "UPDATE gobase_leases SET expires_ms=" + now + "+" + first + " WHERE resource=" + second + " AND holder=" + third + " AND expires_ms>" + now
	match := " FROM gobase_leases WHERE resource=" + first + " AND holder=" + second + " AND expires_ms>" + now
	b.drop = "DELETE" + match
	b.owns = "SELECT 1" + match
	return b, nil
}

// Migrate creates gobase_leases if absent. Check preexisting schema separately.
func (b *Backend) Migrate(ctx context.Context) error {
	_, err := b.db.ExecContext(ctx, b.ddl)
	return err
}

// Claim serializes inserts and takes over expired rows using database time.
func (b *Backend) Claim(ctx context.Context, key, holder string, ttl time.Duration) (bool, error) {
	if ttl < time.Millisecond || holder == "" {
		return false, distlock.ErrInvalid
	}
	return b.mutate(ctx, key, true, b.claim, holder, ttl.Milliseconds(), key)
}

// Renew requires an unexpired row, even if nobody else has claimed it yet.
func (b *Backend) Renew(ctx context.Context, key, holder string, ttl time.Duration) (bool, error) {
	if ttl < time.Millisecond || holder == "" {
		return false, distlock.ErrInvalid
	}
	return b.mutate(ctx, key, false, b.renew, ttl.Milliseconds(), key, holder)
}

// Drop removes only the matching live row.
func (b *Backend) Drop(ctx context.Context, key, holder string) (bool, error) {
	if holder == "" {
		return false, distlock.ErrInvalid
	}
	return b.mutate(ctx, key, false, b.drop, key, holder)
}

// Lock before sampling time: MySQL CURRENT_TIMESTAMP is fixed at statement
// start and would otherwise include time spent waiting for a row lock.
func (b *Backend) mutate(ctx context.Context, key string, create bool, query string, args ...any) (ok bool, err error) {
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { err = rollback(tx, err) }()
	if create {
		if _, err = tx.ExecContext(ctx, b.insert, key); err != nil {
			return false, err
		}
	}
	var one int
	if err = tx.QueryRowContext(ctx, b.lock, key).Scan(&one); errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func rollback(tx *sql.Tx, err error) error {
	if e := tx.Rollback(); e != nil && !errors.Is(e, sql.ErrTxDone) {
		return errors.Join(err, e)
	}
	return err
}
