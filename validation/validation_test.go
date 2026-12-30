package validation_test

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/norastack/gobase/errorsx"
	"github.com/norastack/gobase/validation"
)

func TestAggregate(t *testing.T) {
	err := validation.Validate(
		validation.Required("active", new(false)),
		validation.Required("count", new(0)),
		validation.Required[int]("age", nil),
		validation.NonBlank("display.name", "\t　"),
		validation.Length("bio", "中文", 2, 2),
		validation.Length("token", "SYNTHETIC", 1, 3),
		validation.Range("ratio", math.NaN(), 0, 1),
	)
	want := []validation.Issue{{Field: "age", Rule: "Required"}, {Field: "display.name", Rule: "NonBlank"}, {Field: "token", Rule: "Length"}, {Field: "ratio", Rule: "Range"}}
	var v *validation.Violations
	if !errors.As(err, &v) || !slices.Equal(v.Issues(), want) || strings.Contains(err.Error()+v.Error(), "SYNTHETIC") {
		t.Fatal(err)
	}
	v.Issues()[0].Field = "changed"
	if !slices.Equal(v.Issues(), want) {
		t.Fatal("escaped mutation")
	}
	if e, ok := errorsx.Lookup(err); !ok || e.Kind() != errorsx.InvalidArgument || e.Reason() != "InvalidArgument.Validation" {
		t.Fatal("classification")
	}
	if validation.Validate(validation.Range("number", 2, 1, 2)) != nil {
		t.Fatal("inclusive")
	}
}

func TestInvalidRule(t *testing.T) {
	for _, c := range []validation.Check{
		validation.Length("x", "", 2, 1),
		validation.Range("x", 0, 3, 1),
		validation.NonBlank("value..a", ""),
		validation.NonBlank("user\nname", ""),
	} {
		if !errors.Is(validation.Validate(c), validation.ErrRule) {
			t.Fatal(c)
		}
	}
	valid := validation.NonBlank("x", "ok")
	if !errors.Is(validation.Validate(valid, valid), validation.ErrRule) {
		t.Fatal("duplicate")
	}
	if _, e := validation.New[int](); !errors.Is(e, validation.ErrRule) {
		t.Fatal(e)
	}
	if _, e := validation.New(validation.Rule[int]{Field: "x", Name: "N"}); !errors.Is(e, validation.ErrRule) {
		t.Fatal(e)
	}
	if e := new(validation.Validator[int]).Validate(2); !errors.Is(e, validation.ErrRule) {
		t.Fatal(e)
	}
}

func TestSelection(t *testing.T) {
	rules := []validation.Rule[int]{
		{Field: "a", Name: "Positive", Valid: func(n int) bool { return n > 0 }},
		{Field: "b", Name: "Even", Valid: func(n int) bool { return n%2 == 0 }},
	}
	v, e := validation.New(rules...)
	if e != nil {
		t.Fatal(e)
	}
	rules[0].Valid = nil
	if !errors.Is(v.Validate(1, "b", "typo"), validation.ErrField) {
		t.Fatal("unknown field")
	}
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			var failed *validation.Violations
			if v.Validate(1, "a") != nil || !errors.As(v.Validate(-1, "b", "a", "a"), &failed) || len(failed.Issues()) != 2 || failed.Issues()[0].Field != "a" {
				t.Error("selection")
			}
		})
	}
	wg.Wait()
}

func ExampleValidate() {
	err := validation.Validate(validation.Required("enabled", new(false)), validation.Range("page", 0, 1, 100))
	var v *validation.Violations
	if errors.As(err, &v) {
		fmt.Println(v.Issues())
	}
	// Output: [{page Range}]
}
