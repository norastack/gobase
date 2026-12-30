// Package sqlpool opens a database/sql pool with explicit limits and a
// context-bound startup probe. The caller selects the driver and credentials.
package sqlpool

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"reflect"
	"time"
)

// ErrProbe marks failure after Open acquired the connector and attempted to
// close the pool. The caller must not close the connector a second time.
var ErrProbe = errors.New("sqlpool: startup probe failed")

// Config defines the limits for one pool. No defaults are inferred.
type Config struct {
	MaxOpen     int           // Required, positive.
	MaxIdle     int           // Between zero (no idle connections) and MaxOpen.
	MaxLifetime time.Duration // Zero disables age-based expiry.
	MaxIdleTime time.Duration // Zero disables idle expiry.
	PingTimeout time.Duration // Required, positive.
}

// Validate checks the limits without acquiring the connector.
func (c Config) Validate() error {
	switch {
	case c.MaxOpen < 1:
		return errors.New("sqlpool: MaxOpen must be positive")
	case c.MaxIdle < 0 || c.MaxIdle > c.MaxOpen:
		return errors.New("sqlpool: MaxIdle must be between zero and MaxOpen")
	case c.MaxLifetime < 0:
		return errors.New("sqlpool: MaxLifetime must not be negative")
	case c.MaxIdleTime < 0:
		return errors.New("sqlpool: MaxIdleTime must not be negative")
	case c.PingTimeout <= 0:
		return errors.New("sqlpool: PingTimeout must be positive")
	}
	return nil
}

// Open validates cfg, connector and ctx before taking ownership of connector.
// Supply a dedicated connector. After validation the pool owns it, even if
// probing fails. Use errors.Is(err, ErrProbe) to distinguish these failures
// from pre-acquisition errors. Close the returned pool on success.
//
// The driver must honor cancellation. PingContext only verifies connection
// acquisition for connections that do not implement driver.Pinger.
func Open(ctx context.Context, connector driver.Connector, cfg Config) (*sql.DB, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if isNil(connector) {
		return nil, errors.New("sqlpool: nil connector")
	}
	if isNil(ctx) {
		return nil, errors.New("sqlpool: nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(cfg.MaxOpen)
	db.SetMaxIdleConns(cfg.MaxIdle)
	db.SetConnMaxLifetime(cfg.MaxLifetime)
	db.SetConnMaxIdleTime(cfg.MaxIdleTime)
	probe, cancel := context.WithTimeout(ctx, cfg.PingTimeout)
	defer cancel()
	err := db.PingContext(probe)
	// A slow driver may return success after the deadline.
	expired := probe.Err()
	if deadline, ok := probe.Deadline(); expired == nil && ok && !time.Now().Before(deadline) {
		// The socket deadline may fire before the context timer runs.
		expired = context.DeadlineExceeded
	}
	if expired != nil && !errors.Is(err, expired) {
		err = errors.Join(err, expired)
	}
	if err != nil {
		return nil, &probeError{errors.Join(err, db.Close())}
	}
	return db, nil
}

func isNil(v any) bool {
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Invalid:
		return true
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	}
	return false
}

// Keep driver diagnostics available to errors.Is/As without printing secrets.
type probeError struct{ cause error }

func (*probeError) Error() string        { return ErrProbe.Error() }
func (*probeError) Is(target error) bool { return target == ErrProbe }
func (e *probeError) Unwrap() error      { return e.cause }
