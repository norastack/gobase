// Package gormstore implements store.Repository on a borrowed GORM handle.
// Construct it with a trusted model and a root database or transaction.
// It preserves the caller's logger and never migrates tables implicitly.
package gormstore

import (
	"context"
	"errors"
	"reflect"
	"strings"

	"github.com/norastack/gobase/store"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// Repository applies tenant and primary-key predicates independently of caller filters.
type Repository[T any, K store.Key] struct {
	db          *gorm.DB
	policy      *store.Policy
	tenant, key *schema.Field
	columns     map[string]*schema.Field
}

// New validates model T (a struct, not a pointer) and its database column
// names. The primary key must be ID alone or ID and Tenant. Tenant must be a
// string. Identity fields cannot be auto-updated. Identity and allowlisted
// fields must not use serializers because predicates and map updates bind
// raw values. Serialized fields cannot have defaults or automatic updates.
// The deployed schema must enforce the same uniqueness constraints.
func New[T any, K store.Key](db *gorm.DB, cfg store.Config) (*Repository[T, K], error) {
	if err := checkDB(db); err != nil {
		return nil, err
	}
	if reflect.TypeFor[T]().Kind() != reflect.Struct {
		return nil, store.ErrConfig
	}
	policy, err := store.NewPolicy(cfg)
	if err != nil {
		return nil, err
	}
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(new(T)); err != nil {
		return nil, errors.Join(store.ErrConfig, err)
	}
	s := stmt.Schema
	seen := make(map[string]bool)
	for _, field := range s.Fields {
		if field.DBName == "" {
			continue
		}
		// GORM may write raw defaults on create and raw timestamps on map
		// updates even when a column is outside the repository allowlists.
		if field.Serializer != nil && (field.AutoUpdateTime != 0 || field.HasDefaultValue) {
			return nil, store.ErrConfig
		}
		folded := strings.ToLower(field.DBName)
		if seen[folded] {
			return nil, store.ErrConfig
		}
		seen[folded] = true
	}
	switch db.Name() {
	case "mysql", "sqlite", "postgres":
	default:
		return nil, store.ErrConfig
	}
	tenant, key := s.FieldsByDBName[cfg.Tenant], s.FieldsByDBName[cfg.ID]
	for _, field := range []*schema.Field{tenant, key} {
		if field == nil || !field.Creatable || !field.Readable || field.Serializer != nil || field.AutoUpdateTime != 0 {
			return nil, store.ErrConfig
		}
	}
	if !key.PrimaryKey ||
		key.FieldType != reflect.TypeFor[K]() || tenant.FieldType != reflect.TypeFor[string]() {
		return nil, store.ErrConfig
	}
	for _, field := range s.PrimaryFields {
		if field != key && field != tenant {
			return nil, store.ErrConfig
		}
	}
	for i, names := range [][]string{cfg.Filterable, cfg.Sortable, cfg.Mutable} {
		for _, name := range names {
			field := s.FieldsByDBName[name]
			if field == nil || !field.Readable || field.Serializer != nil || i == 2 && !field.Updatable {
				return nil, store.ErrConfig
			}
		}
	}
	return &Repository[T, K]{db: db, policy: policy, tenant: tenant, key: key, columns: s.FieldsByDBName}, nil
}

func checkDB(db *gorm.DB) error {
	if db == nil || db.Config == nil || db.Statement == nil || db.DryRun || db.Statement.Unscoped {
		return store.ErrConfig
	}
	return db.Error
}

func checkContext(ctx context.Context) error {
	if ctx == nil {
		return errors.New("gormstore: nil context")
	}
	return ctx.Err()
}

func session(ctx context.Context, db *gorm.DB) *gorm.DB {
	return db.Session(&gorm.Session{NewDB: true, Context: ctx})
}

func (r *Repository[T, K]) check(ctx context.Context, tenant string) error {
	if r == nil || r.policy == nil {
		return store.ErrConfig
	}
	if err := checkContext(ctx); err != nil {
		return err
	}
	if tenant == "" || strings.TrimSpace(tenant) != tenant {
		return store.ErrTenant
	}
	return nil
}

func empty[K store.Key](id K) bool {
	var zero K
	if s, ok := any(id).(string); ok && strings.TrimSpace(s) == "" {
		return true
	}
	return id == zero
}

func eq(name string, value any) clause.Eq {
	return clause.Eq{Column: clause.Column{Name: name}, Value: value}
}

func (r *Repository[T, K]) filters(filters []store.Filter) error {
	if err := r.policy.CheckFilters(filters); err != nil {
		return err
	}
	for _, f := range filters {
		if r.columns[f.Column].FieldType != reflect.TypeOf(f.Value) {
			return store.ErrFilter
		}
	}
	return nil
}

// Retain the indexable predicate and additionally require exact string identity,
// even on a column configured with case-insensitive or space-padding collation.
func identity(db *gorm.DB, name string, value any) *gorm.DB {
	db = db.Where(eq(name, value))
	if _, ok := value.(string); !ok {
		return db
	}
	var expr string
	switch db.Name() {
	case "mysql":
		expr = "CAST(? AS BINARY) = CAST(? AS BINARY)"
	case "sqlite":
		expr = "CAST(? AS BLOB) = CAST(? AS BLOB)"
	case "postgres":
		expr = "CAST(? AS TEXT) COLLATE \"C\" = CAST(? AS TEXT) COLLATE \"C\""
	}
	return db.Where(clause.Expr{SQL: expr, Vars: []any{clause.Column{Name: name}, value}})
}

func (r *Repository[T, K]) scoped(ctx context.Context, tenant string, filters []store.Filter) *gorm.DB {
	db := identity(session(ctx, r.db).Model(new(T)), r.tenant.DBName, tenant)
	for _, f := range filters {
		db = db.Where(eq(f.Column, f.Value))
	}
	return db
}

func (r *Repository[T, K]) one(ctx context.Context, tenant string, id K, filters []store.Filter) (*gorm.DB, error) {
	if err := r.check(ctx, tenant); err != nil {
		return nil, err
	}
	if empty(id) {
		return nil, store.ErrKey
	}
	if err := r.filters(filters); err != nil {
		return nil, err
	}
	return identity(r.scoped(ctx, tenant, filters), r.key.DBName, id), nil
}

func affected(result *gorm.DB) error {
	if result.Error != nil {
		return result.Error
	}
	switch result.RowsAffected {
	case 0:
		return store.ErrNoMatch
	case 1:
		return nil
	default:
		return store.ErrMultiple
	}
}

// Create inserts one record. The model must already carry the trusted tenant.
// A zero key is allowed only for an auto-incrementing column.
func (r *Repository[T, K]) Create(ctx context.Context, tenant string, row *T) error {
	if err := r.check(ctx, tenant); err != nil {
		return err
	}
	if row == nil {
		return store.ErrConfig
	}
	value := reflect.ValueOf(row)
	if actual, _ := r.tenant.ValueOf(ctx, value); actual != tenant {
		return store.ErrTenant
	}
	id, _ := r.key.ValueOf(ctx, value)
	if k, ok := id.(K); !ok || empty(k) && !r.key.AutoIncrement {
		return store.ErrKey
	}
	return affected(session(ctx, r.db).Omit(clause.Associations).Create(row))
}

// Get returns one record or an error matching store.ErrNotFound.
func (r *Repository[T, K]) Get(ctx context.Context, tenant string, id K) (T, error) {
	var row T
	db, err := r.one(ctx, tenant, id, nil)
	if err != nil {
		return row, err
	}
	err = db.Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = errors.Join(store.ErrNotFound, err)
	}
	if err != nil {
		var zero T
		return zero, err
	}
	return row, nil
}

// List counts and reads with identical tenant and filter predicates. Use a
// transaction with suitable isolation if the two reads require one snapshot.
func (r *Repository[T, K]) List(ctx context.Context, tenant string, q store.Query) ([]T, int64, error) {
	if err := r.check(ctx, tenant); err != nil {
		return nil, 0, err
	}
	plan, err := r.policy.Plan(q)
	if err != nil {
		return nil, 0, err
	}
	if err := r.filters(plan.Where); err != nil {
		return nil, 0, err
	}
	var count int64
	if err = r.scoped(ctx, tenant, plan.Where).Count(&count).Error; err != nil {
		return nil, 0, err
	}
	db := r.scoped(ctx, tenant, plan.Where)
	for _, o := range plan.Order {
		db = db.Order(clause.OrderByColumn{Column: clause.Column{Name: o.Column}, Desc: o.Desc})
	}
	var rows []T
	if err = db.Offset(plan.Offset).Limit(plan.Limit).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, count, nil
}

// Update applies exact replacements (including zero values), never an upsert.
// Add a version filter and supply the next version to detect concurrent edits.
func (r *Repository[T, K]) Update(ctx context.Context, tenant string, id K, changes store.Changes, match ...store.Filter) error {
	db, err := r.one(ctx, tenant, id, match)
	if err != nil {
		return err
	}
	if err = r.policy.CheckChanges(changes); err != nil {
		return err
	}
	for name, value := range changes {
		if r.columns[name].FieldType != reflect.TypeOf(value) {
			return store.ErrChanges
		}
	}
	return affected(db.Omit(clause.Associations, r.tenant.DBName, r.key.DBName).Updates(map[string]any(changes)))
}

// Delete removes a matching row, respecting the model's GORM soft-delete policy.
func (r *Repository[T, K]) Delete(ctx context.Context, tenant string, id K, match ...store.Filter) error {
	db, err := r.one(ctx, tenant, id, match)
	if err != nil {
		return err
	}
	return affected(db.Omit(clause.Associations).Delete(new(T)))
}
