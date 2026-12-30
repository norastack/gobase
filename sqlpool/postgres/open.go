// Package postgres opens PostgreSQL pools using the native driver's DSN parser.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/norastack/gobase/sqlpool"
)

var errDSN = errors.New("sqlpool/postgres: invalid DSN")

// Open creates and probes one pool. The caller owns the returned pool.
// Supply a trusted DSN with explicit endpoint, database and TLS settings.
func Open(ctx context.Context, dsn string, cfg sqlpool.Config) (*sql.DB, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(dsn) == "" {
		return nil, errDSN
	}
	parsed, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errDSN
	}
	connector := stdlib.GetConnector(*parsed)
	return sqlpool.Open(ctx, connector, cfg)
}
