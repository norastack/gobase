//go:build cgo

package gormstore_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/norastack/gobase/store"
	gormstore "github.com/norastack/gobase/store/gorm"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type item struct {
	Tenant  string `gorm:"primaryKey;type:text COLLATE NOCASE"`
	ID      int    `gorm:"primaryKey;autoIncrement:false"`
	Name    string
	Version int
	Active  bool
}

var _ store.Repository[item, int] = (*gormstore.Repository[item, int])(nil)

func config() store.Config {
	return store.Config{Tenant: "tenant", ID: "id", Filterable: []string{"version", "active", "name"}, Mutable: []string{"version", "active", "name"}, Sortable: []string{"version"}, DefaultSize: 2, MaxSize: 10}
}

func open(dsn string) (*gorm.DB, func()) {
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		panic(err)
	}
	raw, err := db.DB()
	if err != nil {
		panic(err)
	}
	raw.SetMaxOpenConns(1)
	return db, func() {
		if err := raw.Close(); err != nil {
			panic(err)
		}
	}
}

func ExampleNew() {
	db, closeDB := open(":memory:")
	defer closeDB()
	ctx := context.Background()
	if err := gormstore.Migrate(ctx, db, &item{}); err != nil {
		panic(err)
	}
	repo, err := gormstore.New[item, int](db, config())
	if err != nil {
		panic(err)
	}
	if err = repo.Create(ctx, "one", &item{Tenant: "one", ID: 1, Name: "demo"}); err != nil {
		panic(err)
	}
	row, err := repo.Get(ctx, "one", 1)
	fmt.Println(row.Name, err)
	// Output: demo <nil>
}

func setup(t *testing.T) (*gorm.DB, *gormstore.Repository[item, int]) {
	t.Helper()
	db, closeDB := open(filepath.Join(t.TempDir(), "store.db"))
	t.Cleanup(closeDB)
	if err := gormstore.Migrate(t.Context(), db, &item{}); err != nil {
		t.Fatal(err)
	}
	repo, err := gormstore.New[item, int](db, config())
	if err != nil {
		t.Fatal(err)
	}
	return db, repo
}

type sameTable item

func (*sameTable) TableName() string { return "ITEMS" }

func TestMigrateAndSchema(t *testing.T) {
	db, closeDB := open(":memory:")
	defer closeDB()
	for _, models := range [][]any{nil, {&item{}, &item{}}, {&item{}, &sameTable{}}, {&item{}, nil}, {(*item)(nil)}, {item{}}} {
		if err := gormstore.Migrate(t.Context(), db, models...); !errors.Is(err, store.ErrConfig) {
			t.Fatal(err)
		}
		if db.Migrator().HasTable(&item{}) {
			t.Fatal("partially migrated invalid input")
		}
	}
	cfg := config()
	if _, err := gormstore.New[item, string](db, cfg); !errors.Is(err, store.ErrConfig) {
		t.Fatal(err)
	}
	if _, err := gormstore.New[*item, int](db, cfg); !errors.Is(err, store.ErrConfig) {
		t.Fatal(err)
	}
	cfg.Mutable = []string{"missing"}
	if _, err := gormstore.New[item, int](db, cfg); !errors.Is(err, store.ErrConfig) {
		t.Fatal(err)
	}
}

func TestTenantAndPaging(t *testing.T) {
	_, r := setup(t)
	ctx := t.Context()
	for _, tenant := range []string{"red", "blue"} {
		for _, id := range []int{4, 2, 3, 1} {
			if err := r.Create(ctx, tenant, &item{Tenant: tenant, ID: id, Name: "origin", Active: id != 4, Version: id % 2}); err != nil {
				t.Fatal(err)
			}
		}
	}
	q := store.Query{Page: 1, Where: []store.Filter{{Column: "active", Value: true}}, Order: []store.Order{{Column: "version", Desc: true}}}
	rows, total, err := r.List(ctx, "red", q)
	if err != nil || total != 3 || len(rows) != 2 || rows[0].ID != 1 || rows[1].ID != 3 || rows[0].Tenant != "red" {
		t.Fatal(rows, total, err)
	}
	q.Page = 2
	rows, total, err = r.List(ctx, "red", q)
	if err != nil || total != 3 || len(rows) != 1 || rows[0].ID != 2 {
		t.Fatal(rows, total, err)
	}
	if _, err = r.Get(ctx, "RED", 1); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("collation mismatch", err)
	}
	if err = r.Delete(ctx, "REd", 1); !errors.Is(err, store.ErrNoMatch) {
		t.Fatal(err)
	}
	if err = r.Update(ctx, "red", 1, store.Changes{"name": "", "active": false, "version": 0}); err != nil {
		t.Fatal(err)
	}
	row, err := r.Get(ctx, "red", 1)
	if err != nil || row.Active || row.Name != "" || row.Version != 0 {
		t.Fatal(row, err)
	}
	if err = r.Delete(ctx, "red", 1); err != nil {
		t.Fatal(err)
	}
	if err = r.Update(ctx, "red", 1, store.Changes{"name": "absent"}); !errors.Is(err, store.ErrNoMatch) {
		t.Fatal(err)
	}
	if _, err = r.Get(ctx, "red", 1); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	row, err = r.Get(ctx, "blue", 1)
	if err != nil || !row.Active || row.Name != "origin" {
		t.Fatal(row, err)
	}
	rows, total, err = r.List(ctx, "blue", store.Query{Page: 1, Where: []store.Filter{{Column: "name", Value: "' OR 1=1 --"}}})
	if err != nil || total != 0 || len(rows) != 0 {
		t.Fatal(rows, total, err)
	}
}

func TestRejectBeforeSQL(t *testing.T) {
	db, r := setup(t)
	ctx := t.Context()
	var calls atomic.Int32
	record := func(*gorm.DB) { calls.Add(1) }
	if err := errors.Join(
		db.Callback().Query().Before("gorm:query").Register("record", record),
		db.Callback().Create().Before("gorm:create").Register("record", record),
		db.Callback().Update().Before("gorm:update").Register("record", record),
		db.Callback().Delete().Before("gorm:delete").Register("record", record),
	); err != nil {
		t.Fatal(err)
	}
	for _, q := range []store.Query{
		{}, {Page: 1, Order: []store.Order{{Column: "id; drop table items"}}},
		{Page: 1, Where: []store.Filter{{Column: "tenant", Value: "other"}}},
		{Page: 1, Where: []store.Filter{{Column: "version", Value: "0"}}},
		{Page: 1, Where: []store.Filter{{Column: "name", Value: gorm.Expr("name")}}},
	} {
		if _, _, err := r.List(ctx, "one", q); err == nil {
			t.Fatal(q)
		}
	}
	for _, change := range []store.Changes{nil, {"tenant": "other"}, {"id": 2}, {"name": gorm.Expr("name")}, {"version": "0"}} {
		if err := r.Update(ctx, "one", 1, change); !errors.Is(err, store.ErrChanges) {
			t.Fatal(err)
		}
	}
	if err := r.Create(ctx, "one", &item{Tenant: "two", ID: 1}); !errors.Is(err, store.ErrTenant) {
		t.Fatal(err)
	}
	if err := r.Delete(ctx, "one", 0); !errors.Is(err, store.ErrKey) {
		t.Fatal(err)
	}
	if err := r.Delete(ctx, " ", 1); !errors.Is(err, store.ErrTenant) {
		t.Fatal(err)
	}
	if err := r.Delete(ctx, "one", 1, store.Filter{Column: "tenant", Value: "two"}); !errors.Is(err, store.ErrFilter) {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("ran SQL on invalid input")
	}
}

func TestVersionConflict(t *testing.T) {
	_, r := setup(t)
	ctx := t.Context()
	if err := r.Create(ctx, "one", &item{Tenant: "one", ID: 1}); err != nil {
		t.Fatal(err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			err := r.Update(ctx, "one", 1, store.Changes{"version": 1}, store.Filter{Column: "version", Value: 0})
			if err == nil {
				wins.Add(1)
			} else if !errors.Is(err, store.ErrNoMatch) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal(wins.Load())
	}
}

func TestTransaction(t *testing.T) {
	db, r := setup(t)
	stop := errors.New("stop")
	for i, mode := range []string{"error", "panic", "cancel", "commit"} {
		id := i + 1
		ctx, cancel := context.WithCancel(t.Context())
		err := func() (err error) {
			defer func() {
				if recovered := recover(); recovered != nil {
					if recovered != stop || mode != "panic" {
						panic(recovered)
					}
					err = stop
				}
			}()
			return gormstore.WithinTx(ctx, db, nil, func(ctx context.Context, tx *gorm.DB) error {
				bound, err := gormstore.New[item, int](tx, config())
				if err != nil {
					return err
				}
				if err = bound.Create(ctx, "one", &item{Tenant: "one", ID: id}); err != nil {
					return err
				}
				switch mode {
				case "error":
					return stop
				case "panic":
					panic(stop)
				case "cancel":
					cancel()
				}
				return nil
			})
		}()
		cancel()
		if mode == "commit" {
			if err != nil {
				t.Fatal(err)
			}
			if _, err = r.Get(t.Context(), "one", id); err != nil {
				t.Fatal(err)
			}
		} else {
			expected := stop
			if mode == "cancel" {
				expected = context.Canceled
			}
			if !errors.Is(err, expected) {
				t.Fatal(mode, err)
			}
			if _, err = r.Get(t.Context(), "one", id); !errors.Is(err, store.ErrNotFound) {
				t.Fatal(mode, err)
			}
		}
	}
}

type fixedTimeKeyItem struct {
	Tenant    string `gorm:"primaryKey"`
	UpdatedAt int64  `gorm:"primaryKey;autoIncrement:false;autoUpdateTime:false"`
	Name      string
}

func TestManagedColumns(t *testing.T) {
	db, closeDB := open(":memory:")
	defer closeDB()
	cfg := store.Config{Tenant: "tenant", ID: "id", DefaultSize: 1, MaxSize: 10}
	type encodedTenant struct {
		Tenant string `gorm:"serializer:json"`
		ID     int
	}
	type encodedID struct {
		Tenant string
		ID     int `gorm:"serializer:json;primaryKey"`
	}
	type encodedName struct {
		Tenant string
		ID     int
		Name   string `gorm:"serializer:json"`
	}
	type timedID struct {
		Tenant    string
		UpdatedAt int64 `gorm:"primaryKey;autoIncrement:false"`
	}
	type timedTenant struct {
		Tenant string `gorm:"autoUpdateTime"`
		ID     int
	}
	if _, err := gormstore.New[encodedTenant, int](db, cfg); !errors.Is(err, store.ErrConfig) {
		t.Fatal("serialized tenant", err)
	}
	if _, err := gormstore.New[encodedID, int](db, cfg); !errors.Is(err, store.ErrConfig) {
		t.Fatal("serialized key", err)
	}
	if _, err := gormstore.New[timedTenant, int](db, cfg); !errors.Is(err, store.ErrConfig) {
		t.Fatal("auto-updated tenant", err)
	}
	if _, err := gormstore.New[encodedName, int](db, cfg); err != nil {
		t.Fatal("serializer outside the allowlists", err)
	}
	for _, group := range []*[]string{&cfg.Mutable, &cfg.Filterable, &cfg.Sortable} {
		*group = []string{"name"}
		if _, err := gormstore.New[encodedName, int](db, cfg); !errors.Is(err, store.ErrConfig) {
			t.Fatal("serialized managed column", cfg, err)
		}
		*group = nil
	}
	cfg.ID = "updated_at"
	if _, err := gormstore.New[timedID, int64](db, cfg); !errors.Is(err, store.ErrConfig) {
		t.Fatal("auto-updated key", err)
	}
}

func TestSerializedImplicitWrites(t *testing.T) {
	type timestamp struct {
		Tenant    string
		ID        int `gorm:"primaryKey;autoIncrement:false"`
		Name      string
		UpdatedAt time.Time `gorm:"serializer:json;type:text"`
	}
	type withDefault struct {
		Tenant string
		ID     int `gorm:"primaryKey;autoIncrement:false"`
		Name   string
		Notes  string `gorm:"serializer:json;default:hello"`
	}
	type plain struct {
		Tenant string
		ID     int `gorm:"primaryKey;autoIncrement:false"`
		Name   string
		Notes  string `gorm:"serializer:json"`
	}
	db, closeDB := open(":memory:")
	defer closeDB()
	cfg := store.Config{Tenant: "tenant", ID: "id", Mutable: []string{"name"}, DefaultSize: 2, MaxSize: 5}
	if _, err := gormstore.New[timestamp, int](db, cfg); !errors.Is(err, store.ErrConfig) {
		t.Fatal("serialized implicit update", err)
	}
	if _, err := gormstore.New[withDefault, int](db, cfg); !errors.Is(err, store.ErrConfig) {
		t.Fatal("serialized default", err)
	}
	ctx := t.Context()
	if err := gormstore.Migrate(ctx, db, &plain{}); err != nil {
		t.Fatal(err)
	}
	r, err := gormstore.New[plain, int](db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for index, notes := range []string{"", `notes with "quotes"`} {
		id := index + 1
		row := plain{Tenant: "one", ID: id, Name: "before", Notes: notes}
		if err = r.Create(ctx, "one", &row); err != nil {
			t.Fatal(err)
		}
		if err = r.Update(ctx, "one", id, store.Changes{"name": "after"}); err != nil {
			t.Fatal(err)
		}
		got, err := r.Get(ctx, "one", id)
		if err != nil || got.Notes != notes || got.Name != "after" {
			t.Fatal(got, err)
		}
	}
}

func TestIdentityRoundTrip(t *testing.T) {
	db, closeDB := open(":memory:")
	defer closeDB()
	ctx := t.Context()
	if err := gormstore.Migrate(ctx, db, &fixedTimeKeyItem{}); err != nil {
		t.Fatal(err)
	}
	cfg := store.Config{Tenant: "tenant", ID: "updated_at", Mutable: []string{"name"}, Filterable: []string{"name"}, DefaultSize: 1, MaxSize: 10}
	r, err := gormstore.New[fixedTimeKeyItem, int64](db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, tenant := range []string{"blue", `"blue"`} {
		if err = r.Create(ctx, tenant, &fixedTimeKeyItem{Tenant: tenant, UpdatedAt: 7, Name: "old"}); err != nil {
			t.Fatal(err)
		}
	}
	const name = `one's "new" name`
	if err = r.Update(ctx, "blue", 7, store.Changes{"name": name}); err != nil {
		t.Fatal(err)
	}
	for tenant, want := range map[string]string{"blue": name, `"blue"`: "old"} {
		row, err := r.Get(ctx, tenant, 7)
		if err != nil || row != (fixedTimeKeyItem{Tenant: tenant, UpdatedAt: 7, Name: want}) {
			t.Fatal(row, err)
		}
		rows, total, err := r.List(ctx, tenant, store.Query{Page: 1, Where: []store.Filter{{Column: "name", Value: want}}})
		if err != nil || total != 1 || len(rows) != 1 || rows[0] != row {
			t.Fatal(rows, total, err)
		}
	}
}

func BenchmarkRepositoryUpdate(b *testing.B) {
	db, closeDB := open(":memory:")
	defer closeDB()
	ctx := b.Context()
	if err := gormstore.Migrate(ctx, db, &item{}); err != nil {
		b.Fatal(err)
	}
	r, err := gormstore.New[item, int](db, config())
	if err != nil {
		b.Fatal(err)
	}
	if err = r.Create(ctx, "blue", &item{Tenant: "blue", ID: 1}); err != nil {
		b.Fatal(err)
	}
	change := store.Changes{"name": "edited"}
	b.ReportAllocs()
	for b.Loop() {
		if err := r.Update(ctx, "blue", 1, change); err != nil {
			b.Fatal(err)
		}
	}
}
