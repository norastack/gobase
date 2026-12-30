package app

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/pflag"
)

// Discover only explicitly tagged fields. Untagged implementation details,
// including the logger and service resources, cannot be set from a file.
type setting struct {
	index []int
	typ   reflect.Type
}
type schema struct {
	keys   []string
	target reflect.Value
	fields map[string]setting
	flags  *pflag.FlagSet
}

func newSchema(c Config, flags *pflag.FlagSet) (*schema, error) {
	s := &schema{flags: flags, fields: map[string]setting{}}
	value := c.Settings
	if value == nil {
		value = c.Options
	}
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer && !v.IsNil() && v.Elem().Kind() == reflect.Struct {
		s.target = v.Elem()
		if err := s.collect(s.target.Type(), nil, "", map[reflect.Type]bool{}); err != nil {
			return nil, err
		}
	} else if c.Settings != nil {
		return nil, errors.New("app: Settings must point to a struct")
	}
	for _, k := range c.FileOnly {
		if _, ok := s.fields[k]; !ok {
			return nil, fmt.Errorf("app: file-only key %q must be a tagged field without a flag", k)
		}
	}
	for alias, key := range c.Aliases {
		if alias == "" || alias != strings.ToLower(alias) || s.knows(alias) || !s.knows(key) {
			return nil, fmt.Errorf("app: invalid configuration alias %q", alias)
		}
	}
	for key := range s.fields {
		s.keys = append(s.keys, key)
	}
	flags.VisitAll(func(f *pflag.Flag) {
		if !cliOnly(f) {
			s.keys = append(s.keys, f.Name)
		}
	})
	slices.Sort(s.keys)
	envKeys := map[string]string{}
	if !c.NoConfig {
		envKeys["CONFIG"] = "config"
	}
	for _, key := range s.keys {
		if key == "" || strings.HasPrefix(key, ".") || strings.HasSuffix(key, ".") || strings.Contains(key, "..") {
			return nil, fmt.Errorf("app: invalid settings key %q", key)
		}
		for i := range key {
			if key[i] == '.' && s.knows(key[:i]) {
				return nil, fmt.Errorf("app: conflicting settings path %q", key)
			}
		}
		if slices.Contains(c.FileOnly, key) {
			continue
		}
		env := envName(key)
		if other, dup := envKeys[env]; dup {
			return nil, fmt.Errorf("app: %q and %q share an environment variable", key, other)
		}
		envKeys[env] = key
	}
	return s, nil
}

func (s *schema) knows(k string) bool {
	_, ok := s.fields[k]
	f := s.flags.Lookup(k)
	return ok || f != nil && !cliOnly(f)
}

func (s *schema) collect(t reflect.Type, path []int, prefix string, stack map[reflect.Type]bool) error {
	if stack[t] {
		return fmt.Errorf("app: recursive settings type %s", t)
	}
	stack[t] = true
	defer delete(stack, t)
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag, ok := f.Tag.Lookup("mapstructure")
		if !ok || !f.IsExported() {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		key := prefix + strings.ToLower(name)
		index := append(append([]int{}, path...), i)
		typ := f.Type
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		if typ.Kind() == reflect.Struct && typ != reflect.TypeOf(time.Time{}) {
			section := key + "."
			if strings.Contains(","+opts+",", ",squash,") {
				section = prefix
			}
			if err := s.collect(typ, index, section, stack); err != nil {
				return err
			}
			continue
		}
		if s.flags.Lookup(key) != nil {
			continue
		}
		if _, exists := s.fields[key]; exists {
			return fmt.Errorf("app: duplicate tagged field %q", key)
		}
		s.fields[key] = setting{index, f.Type}
	}
	return nil
}

// Decode into separate leaf values; do not rewrite unrelated options,
// embedded pointers or runtime state.
func (f setting) decode(raw any) (reflect.Value, error) {
	dst := reflect.New(f.typ)
	dec, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		Result: dst.Interface(), WeaklyTypedInput: true,
		DecodeHook: mapstructure.ComposeDecodeHookFunc(
			mapstructure.StringToSliceHookFunc(","),
			mapstructure.StringToTimeDurationHookFunc(),
			mapstructure.StringToTimeHookFunc(time.RFC3339Nano),
			checkedInteger,
		),
	})
	if err != nil {
		return reflect.Value{}, err
	}
	if err = dec.Decode(raw); err != nil {
		return reflect.Value{}, err
	}
	return dst.Elem(), nil
}

// mapstructure's weak numeric casts may truncate floats or wrap small ints.
func checkedInteger(from, to reflect.Type, v any) (any, error) {
	if to.Kind() == reflect.Pointer || from == to {
		return v, nil
	}
	kind := to.Kind()
	if kind < reflect.Int || kind > reflect.Uint64 {
		return v, nil
	}
	if from.Kind() == reflect.Float32 || from.Kind() == reflect.Float64 {
		return nil, errors.New("expected an integer")
	}
	text := fmt.Sprint(v)
	if kind <= reflect.Int64 {
		return strconv.ParseInt(text, 10, to.Bits())
	}
	return strconv.ParseUint(text, 10, to.Bits())
}

// set allocates missing embedded struct pointers only on successful decoding.
// Its undo function also removes any newly created pointer.
func (f setting) set(root, value reflect.Value) func() {
	var undo func()
	for _, i := range f.index {
		if root.Kind() == reflect.Pointer {
			if root.IsNil() {
				if undo == nil {
					field := root
					undo = func() { field.SetZero() }
				}
				root.Set(reflect.New(root.Type().Elem()))
			}
			root = root.Elem()
		}
		root = root.Field(i)
	}
	if undo == nil {
		old := reflect.New(root.Type()).Elem()
		old.Set(root)
		undo = func() { root.Set(old) }
	}
	root.Set(value)
	return undo
}
