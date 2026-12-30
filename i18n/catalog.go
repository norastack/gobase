// Package i18n loads immutable catalogs of reviewed public messages.
// It never interpolates values, reflects input or changes a process locale.
package i18n

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

var (
	ErrCatalog = errors.New("i18n: invalid catalog")
	ErrLocale  = errors.New("i18n: invalid or duplicate locale")
	ErrMessage = errors.New("i18n: invalid, duplicate or missing default message")
)

// Catalog is safe for concurrent lookup. Construct it with New or Load.
type Catalog struct {
	base     string
	messages map[string]map[string]string
	order    []string
}

// New snapshots all messages. The default locale must cover every message ID.
// Locales are ASCII language tags with optional hyphen-separated subtags.
func New(defaultLocale string, messages map[string]map[string]string) (*Catalog, error) {
	base := normalize(defaultLocale)
	if base == "" {
		return nil, ErrLocale
	}
	c := &Catalog{base: base, messages: make(map[string]map[string]string)}
	for locale, items := range messages {
		tag := normalize(locale)
		if tag == "" || c.messages[tag] != nil {
			return nil, ErrLocale
		}
		if len(items) == 0 {
			return nil, ErrCatalog
		}
		for id, text := range items {
			if !validID(id) || !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
				return nil, ErrMessage
			}
		}
		c.messages[tag] = maps.Clone(items)
		c.order = append(c.order, tag)
	}
	if c.messages[base] == nil {
		return nil, ErrLocale
	}
	for _, items := range c.messages {
		for id := range items {
			if c.messages[base][id] == "" {
				return nil, ErrMessage
			}
		}
	}
	slices.Sort(c.order)
	return c, nil
}

func validID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, b := range id {
		if b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '.' || b == '-' || b == '_' {
			continue
		}
		return false
	}
	return true
}

// Load reads <locale>.json files directly inside dir from an fs.FS. Each
// file contains one flat object mapping IDs to strings, at most 1 MiB.
// A bad file fails the entire load. Use a trusted filesystem.
func Load(fsys fs.FS, dir, defaultLocale string) (*Catalog, error) {
	if fsys == nil || !fs.ValidPath(dir) {
		return nil, ErrCatalog
	}
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	data := make(map[string]map[string]string)
	for _, entry := range entries {
		name := entry.Name()
		tag, ok := strings.CutSuffix(name, ".json")
		if !ok || entry.IsDir() {
			continue
		}
		if normalize(tag) == "" {
			return nil, ErrLocale
		}
		f, err := fsys.Open(path.Join(dir, name))
		if err != nil {
			return nil, err
		}
		contents, readErr := io.ReadAll(io.LimitReader(f, (1<<20)+1))
		if err := errors.Join(readErr, f.Close()); err != nil {
			return nil, err
		}
		if len(contents) > 1<<20 || !utf8.Valid(contents) {
			return nil, ErrCatalog
		}
		dec := json.NewDecoder(strings.NewReader(string(contents)))
		if t, e := dec.Token(); e != nil || t != json.Delim('{') {
			return nil, ErrCatalog
		}
		items := make(map[string]string)
		for dec.More() {
			key, e := dec.Token()
			id, ok := key.(string)
			if e != nil || !ok {
				return nil, ErrCatalog
			}
			if _, dup := items[id]; dup {
				return nil, ErrMessage
			}
			var text string
			if dec.Decode(&text) != nil {
				return nil, ErrMessage
			}
			items[id] = text
		}
		if t, e := dec.Token(); e != nil || t != json.Delim('}') {
			return nil, ErrCatalog
		}
		if _, e := dec.Token(); e != io.EOF {
			return nil, ErrCatalog
		}
		data[tag] = items
	}
	return New(defaultLocale, data)
}

// Lookup tries the requested locale, then parent tags, then the configured
// default. Unknown IDs return ("",false); the ID itself is never echoed.
func (c *Catalog) Lookup(locale, id string) (string, bool) {
	for tag := normalize(locale); tag != ""; tag = parent(tag) {
		if s, ok := c.messages[tag][id]; ok {
			return s, true
		}
	}
	s, ok := c.messages[c.base][id]
	return s, ok
}

type localeKey struct{}

// WithLocale selects a single language for a request. An invalid tag selects
// the catalog default at lookup time.
func WithLocale(ctx context.Context, locale string) context.Context {
	return context.WithValue(ctx, localeKey{}, normalize(locale))
}

// Locale returns the normalized context language, or an empty string.
func Locale(ctx context.Context) string {
	s, _ := ctx.Value(localeKey{}).(string)
	return s
}

// Text uses the locale attached to ctx.
func (c *Catalog) Text(ctx context.Context, id string) (string, bool) {
	return c.Lookup(Locale(ctx), id)
}
