package gormstore_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/norastack/gobase/store"
	gormstore "github.com/norastack/gobase/store/gorm"
	"gorm.io/gorm"
)

// A failing transaction exercises rollback paths even in pure-Go builds.
type transaction struct {
	gorm.ConnPool
	commit, rollback           error
	begins, commits, rollbacks int
}

func (tx *transaction) BeginTx(context.Context, *sql.TxOptions) (gorm.ConnPool, error) {
	tx.begins++
	return tx, nil
}
func (tx *transaction) Commit() error   { tx.commits++; return tx.commit }
func (tx *transaction) Rollback() error { tx.rollbacks++; return tx.rollback }

func TestTransactionCleanup(t *testing.T) {
	failed, cleanup := errors.New("failed"), errors.New("cleanup")
	for _, commit := range []bool{true, false} {
		tx := &transaction{rollback: cleanup}
		if commit {
			tx.commit = failed
		}
		db := &gorm.DB{Config: &gorm.Config{ConnPool: tx}}
		db.Statement = &gorm.Statement{DB: db, Context: t.Context(), ConnPool: tx}
		err := gormstore.WithinTx(t.Context(), db, nil, func(context.Context, *gorm.DB) error {
			if commit {
				return nil
			}
			return failed
		})
		if !errors.Is(err, failed) || !errors.Is(err, cleanup) || tx.begins != 1 || tx.rollbacks != 1 || commit != (tx.commits == 1) {
			t.Fatal(err, tx)
		}
	}
}

func TestInvalidHandle(t *testing.T) {
	if err := gormstore.WithinTx(t.Context(), nil, nil, nil); !errors.Is(err, store.ErrConfig) {
		t.Fatal(err)
	}
	if err := gormstore.Migrate(t.Context(), &gorm.DB{}); !errors.Is(err, store.ErrConfig) {
		t.Fatal(err)
	}
}
