package store_test

import (
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/norastack/gobase/pagination"
	"github.com/norastack/gobase/store"
)

func ExamplePolicy_Plan() {
	p, err := store.NewPolicy(store.Config{Tenant: "tenant_id", ID: "id", DefaultSize: 10, MaxSize: 50, Sortable: []string{"priority"}})
	if err != nil {
		panic(err)
	}
	q, err := p.Plan(store.Query{Page: 2, Order: []store.Order{{Column: "priority", Desc: true}}})
	fmt.Println(q.Offset, q.Limit, q.Order, err)
	// Output: 10 10 [{priority true} {id false}] <nil>
}

func config() store.Config {
	return store.Config{Tenant: "tenant_id", ID: "id", DefaultSize: 10, MaxSize: 100, Filterable: []string{"version"}, Sortable: []string{"priority"}, Mutable: []string{"version"}}
}

func TestInvalidPolicy(t *testing.T) {
	for _, col := range []string{"ID", "id", "Tenant_id", "tenant_id", "user.id", "Version", "name desc", "", "*", "name,version"} {
		cfg := config()
		cfg.Mutable = []string{col}
		if _, err := store.NewPolicy(cfg); !errors.Is(err, store.ErrConfig) {
			t.Error(col, err)
		}
	}
	cfg := config()
	cfg.Tenant = "ID"
	if _, err := store.NewPolicy(cfg); !errors.Is(err, store.ErrConfig) {
		t.Fatal(err)
	}
}

func TestPlan(t *testing.T) {
	cfg := config()
	p, err := store.NewPolicy(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Sortable[0] = "different"
	type expr string
	for i, tc := range []struct {
		q   store.Query
		err error
	}{
		{store.Query{Page: 1, Where: []store.Filter{{Column: "version", Value: expr("1")}}}, store.ErrFilter},
		{store.Query{Page: 1, Where: []store.Filter{{Column: "version", Value: 1}, {Column: "version", Value: 1}}}, store.ErrFilter},
		{store.Query{Page: 1, Order: []store.Order{{Column: "priority"}, {Column: "priority"}}}, store.ErrOrder},
		{store.Query{Page: 1, Order: []store.Order{{Column: "different"}}}, store.ErrOrder},
		{store.Query{Page: 1, Size: 101}, pagination.ErrSize},
		{store.Query{Page: math.MaxInt64}, pagination.ErrOverflow},
		{store.Query{Page: 1, Where: []store.Filter{{Column: "version", Value: 0}}, Order: []store.Order{{Column: "priority"}}}, nil},
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			plan, err := p.Plan(tc.q)
			if !errors.Is(err, tc.err) {
				t.Fatal(err)
			}
			if err == nil {
				tc.q.Order[0].Column = "unsafe"
				tc.q.Where[0].Column = "unsafe"
				if plan.Where[0].Column != "version" || plan.Order[0].Column != "priority" || plan.Order[1].Column != "id" {
					t.Fatal(plan)
				}
			}
		})
	}
	if p.CheckChanges(store.Changes{"version": nil}) == nil || p.CheckChanges(store.Changes{"version": 0}) != nil {
		t.Fatal("zero and nil")
	}
}
