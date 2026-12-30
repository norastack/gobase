package gormstore

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"

	"github.com/norastack/gobase/store"
	"gorm.io/gorm"
)

// WithinTx runs fn on a new transaction with the supplied isolation options.
// Use only the callback handle for transaction-bound work. It must not escape
// the callback or be committed or rolled back by fn. A panic is propagated
// after rollback. Commit errors are not retried.
func WithinTx(ctx context.Context, db *gorm.DB, opts *sql.TxOptions, fn func(context.Context, *gorm.DB) error) (err error) {
	if err = checkDB(db); err != nil {
		return err
	}
	if err = checkContext(ctx); err != nil {
		return err
	}
	if fn == nil {
		return errors.New("gormstore: nil transaction callback")
	}
	tx := session(ctx, db).Begin(opts)
	if tx.Error != nil {
		return tx.Error
	}
	committed := false
	defer func() {
		if !committed {
			rollback := tx.Session(&gorm.Session{}).Rollback().Error
			if rollback != nil && !errors.Is(rollback, sql.ErrTxDone) {
				err = errors.Join(err, rollback)
			}
		}
	}()
	if err = fn(ctx, session(ctx, tx)); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	err = tx.Session(&gorm.Session{}).Commit().Error
	committed = err == nil
	return err
}

// Migrate checks an explicit list of pointers to models for duplicate table
// names before running AutoMigrate in order. Migrations can partially succeed
// on failure. Invoke separately from normal application startup.
func Migrate(ctx context.Context, db *gorm.DB, models ...any) error {
	if err := checkDB(db); err != nil {
		return err
	}
	if err := checkContext(ctx); err != nil {
		return err
	}
	if len(models) == 0 {
		return store.ErrConfig
	}
	seen := make(map[string]bool)
	for _, m := range models {
		v := reflect.ValueOf(m)
		if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
			return store.ErrConfig
		}
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(m); err != nil {
			return errors.Join(store.ErrConfig, err)
		}
		table := strings.ToLower(stmt.Table)
		if table == "" || seen[table] {
			return store.ErrConfig
		}
		seen[table] = true
	}
	for _, m := range models {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := session(ctx, db).AutoMigrate(m); err != nil {
			return err
		}
	}
	return nil
}
