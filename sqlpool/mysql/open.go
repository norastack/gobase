// Package mysql opens MySQL pools using the native driver's DSN parser.
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	driver "github.com/go-sql-driver/mysql"
	"github.com/norastack/gobase/sqlpool"
)

var errDSN = errors.New("sqlpool/mysql: invalid DSN")

// Open creates and probes one pool. The caller owns the returned pool.
// Supply a trusted DSN with explicit endpoint, database and TLS settings.
func Open(ctx context.Context, dsn string, cfg sqlpool.Config) (*sql.DB, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(dsn) == "" {
		return nil, errDSN
	}
	parsed, err := driver.ParseDSN(dsn)
	if err != nil {
		return nil, errDSN
	}
	connector, err := driver.NewConnector(parsed)
	if err != nil {
		return nil, errDSN
	}
	return sqlpool.Open(ctx, connector, cfg)
}
