// Package structx reads and copies explicitly selected, exported struct fields.
// It does not traverse nested objects, follow tags or perform type conversions.
package structx

import (
	"errors"
	"fmt"
	"reflect"
)

var (
	ErrSource  = errors.New("structx: expected a struct or non-nil pointer to a struct")
	ErrTarget  = errors.New("structx: expected a non-nil pointer to a writable struct")
	ErrFields  = errors.New("structx: expected distinct, non-empty field names")
	ErrMissing = errors.New("structx: direct field not found")
	ErrAccess  = errors.New("structx: inaccessible field")
	ErrType    = errors.New("structx: incompatible field types")
)

// Extract returns a shallow map keyed by Go field name. Select only trusted
// fields. Missing, promoted, unexported and duplicate fields reject the request.
func Extract(src any, fields ...string) (map[string]any, error) {
	values, err := selectFields(src, fields)
	if err != nil {
		return nil, err
	}
	out := make(map[string]any, len(fields))
	for i, name := range fields {
		out[name] = values[i].Interface()
	}
	return out, nil
}

func selectFields(src any, names []string) ([]reflect.Value, error) {
	v := reflect.Indirect(reflect.ValueOf(src))
	if v.Kind() != reflect.Struct {
		return nil, ErrSource
	}
	if len(names) == 0 {
		return nil, ErrFields
	}
	seen := make(map[string]bool, len(names))
	fields := make([]reflect.Value, len(names))
	for i, name := range names {
		if name == "" || seen[name] {
			return nil, ErrFields
		}
		seen[name] = true
		field, err := direct(v, name)
		if err != nil {
			return nil, fmt.Errorf("structx: source field %d: %w", i, err)
		}
		fields[i] = field
	}
	return fields, nil
}

func direct(v reflect.Value, name string) (reflect.Value, error) {
	field, ok := v.Type().FieldByName(name)
	if !ok || len(field.Index) != 1 {
		return reflect.Value{}, ErrMissing
	}
	if !field.IsExported() {
		return reflect.Value{}, ErrAccess
	}
	return v.Field(field.Index[0]), nil
}

// Copy shallowly copies selected fields from src into dst, a pointer to a
// struct. All fields are checked before any write. Fields equal according to
// reflect.DeepEqual are left untouched. Callers must synchronize shared writes.
func Copy(dst, src any, fields ...string) (changed bool, err error) {
	v := reflect.ValueOf(dst)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return false, ErrTarget
	}
	values, err := selectFields(src, fields)
	if err != nil {
		return false, err
	}
	type assignment struct{ from, to reflect.Value }
	var pending []assignment
	for i, name := range fields {
		target, err := direct(v.Elem(), name)
		if err != nil {
			return false, fmt.Errorf("structx: destination field %d: %w", i, err)
		}
		if !target.CanSet() {
			return false, ErrAccess
		}
		from := values[i]
		if !from.Type().AssignableTo(target.Type()) {
			return false, fmt.Errorf("structx: field %d: %w", i, ErrType)
		}
		if !reflect.DeepEqual(from.Interface(), target.Interface()) {
			pending = append(pending, assignment{from, target})
		}
	}
	for _, op := range pending {
		op.to.Set(op.from)
	}
	return len(pending) > 0, nil
}
