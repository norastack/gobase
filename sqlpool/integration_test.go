package sqlpool_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/norastack/gobase/sqlpool"
	poolmysql "github.com/norastack/gobase/sqlpool/mysql"
	poolpg "github.com/norastack/gobase/sqlpool/postgres"
	"github.com/norastack/gobase/store"
	gormstore "github.com/norastack/gobase/store/gorm"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

type sample struct {
	Tenant string `gorm:"primaryKey;size:64"`
	ID     string `gorm:"primaryKey;size:64"`
	Title  string
}

func TestDrivers(t *testing.T) {
	for _, tc := range []struct {
		env     string
		open    func(context.Context, string, sqlpool.Config) (*sql.DB, error)
		dialect func(*sql.DB) gorm.Dialector
	}{
		{"GOBASE_MYSQL_DSN", poolmysql.Open, func(db *sql.DB) gorm.Dialector { return mysql.New(mysql.Config{Conn: db}) }},
		{"GOBASE_POSTGRES_DSN", poolpg.Open, func(db *sql.DB) gorm.Dialector { return postgres.New(postgres.Config{Conn: db}) }},
	} {
		t.Run(tc.env, func(t *testing.T) {
			t.Parallel()
			dsn := os.Getenv(tc.env)
			if dsn == "" {
				t.Skip("requires isolated test database")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			raw, err := tc.open(ctx, dsn, sqlpool.Config{MaxOpen: 2, MaxIdle: 1, PingTimeout: 3 * time.Second})
			if err != nil {
				t.Fatal("open failed")
			}
			defer func() {
				if err := raw.Close(); err != nil {
					t.Error("close failed")
				}
			}()
			db, err := gorm.Open(tc.dialect(raw), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Discard,
				NamingStrategy: schema.NamingStrategy{TablePrefix: "test_" + strings.ToLower(rand.Text()) + "_"},
			})
			if err != nil {
				t.Fatal("gorm failed")
			}
			if err = gormstore.Migrate(ctx, db, &sample{}); err != nil {
				t.Fatal("migration failed", err)
			}
			defer func() {
				if err := db.Migrator().DropTable(&sample{}); err != nil {
					t.Error("drop table failed")
				}
			}()
			cfg := store.Config{Tenant: "tenant", ID: "id", Mutable: []string{"title"}, Filterable: []string{"title"}, DefaultSize: 1, MaxSize: 5}
			err = gormstore.WithinTx(ctx, db, nil, func(ctx context.Context, tx *gorm.DB) error {
				r, err := gormstore.New[sample, string](tx, cfg)
				if err != nil {
					return err
				}
				for _, tenant := range []string{"blue", "red"} {
					if err = r.Create(ctx, tenant, &sample{Tenant: tenant, ID: "one", Title: "first"}); err != nil {
						return err
					}
				}
				return r.Update(ctx, "blue", "one", store.Changes{"title": "second"}, store.Filter{Column: "title", Value: "first"})
			})
			if err != nil {
				t.Fatal("write", err)
			}
			r, err := gormstore.New[sample, string](db, cfg)
			if err != nil {
				t.Fatal(err)
			}
			rows, n, err := r.List(ctx, "blue", store.Query{Page: 1})
			if err != nil || n != 1 || len(rows) != 1 || rows[0].Title != "second" {
				t.Fatal("list", n, err)
			}
			if err = r.Delete(ctx, "RED", "one"); !errors.Is(err, store.ErrNoMatch) {
				t.Fatal("tenant collation", err)
			}
			if _, err = r.Get(ctx, "red", "ONE"); !errors.Is(err, store.ErrNotFound) {
				t.Fatal("key collation", err)
			}
			row, err := r.Get(ctx, "red", "one")
			if err != nil || row.Title != "first" {
				t.Fatal("tenant isolation", err)
			}
		})
	}
}
