package i18n_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/norastack/gobase/i18n"
)

func TestCatalog(t *testing.T) {
	items := map[string]map[string]string{
		"en":      {"missing": "Missing", "busy": "Try later"},
		"zh":      {"missing": "未找到"},
		"zh-Hant": {"missing": "找不到"},
	}
	c, err := i18n.New("EN", items)
	if err != nil {
		t.Fatal(err)
	}
	items["zh"]["missing"] = "changed"
	if _, ok := c.Lookup("en", "SYNTHETIC"); ok {
		t.Fatal("missing id")
	}
	for _, tc := range []struct{ locale, id, want string }{
		{"zh-CN", "missing", "未找到"}, {"zh-HANT-TW", "missing", "找不到"}, {"zh", "busy", "Try later"}, {"???", "missing", "Missing"}, {"", "missing", "Missing"},
	} {
		got, ok := c.Lookup(tc.locale, tc.id)
		if !ok || got != tc.want {
			t.Fatal(tc, got)
		}
	}
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			ctx := i18n.WithLocale(t.Context(), "zh-CN")
			s, _ := c.Text(ctx, "missing")
			if s != "未找到" || i18n.Locale(t.Context()) != "" {
				t.Error("shared locale")
			}
		})
	}
	wg.Wait()
	for header, want := range map[string]string{
		"": "en", "en;q=0.2, zh;q=0.9": "zh", "fr,zh-Hant": "zh-hant", "zh-TW": "zh", "en;q=0, *": "zh",
		"en;q=0, zh;q=0, *;q=0": "", "fr": "", "*;q=0": "", "en;q=1.001,zh;q=0.1": "zh", "en;q=bad, zh": "zh",
		"en;q=0.0001, zh": "zh", "en;q=1.0, zh": "en", "???": "en",
	} {
		got, ok := c.Negotiate(header)
		if got != want || ok != (want != "") {
			t.Fatal(header, got, ok)
		}
	}
}

func TestLoad(t *testing.T) {
	fsys := fstest.MapFS{
		"messages/en.json":   {Data: []byte(`{"a":"Default"}`)},
		"messages/zh.json":   {Data: []byte(`{"a":"译文"}`)},
		"messages/README.md": {},
	}
	if _, err := i18n.Load(fsys, "missing", "en"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	c, err := i18n.Load(fsys, "messages", "en")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Lookup("zh-hans", "a"); got != "译文" {
		t.Fatal(got)
	}
	for _, doc := range []string{`{"a":""}`, `{"a":"one","a":"two"}`, `{"a":null}`, `{"a":1}`, `{"a":"ok"}[]`, `{"a":`, `{"b":"unknown"}`, `{}`, `[]`, "\xff", string(bytes.Repeat([]byte{'x'}, 1<<20+1))} {
		fsys["messages/zh.json"].Data = []byte(doc)
		if _, err := i18n.Load(fsys, "messages", "en"); err == nil {
			t.Fatal("bad catalog accepted")
		}
	}
	for _, m := range []map[string]map[string]string{
		{"en": {"a": "one"}, "EN": {"a": "two"}},
		{"x-": {"a": "one"}}, {"zh": {"a": "one"}}, {"en": {"bad key": "one"}},
	} {
		if _, err := i18n.New("en", m); err == nil {
			t.Fatal("bad map")
		}
	}
}

func ExampleCatalog_Text() {
	c, err := i18n.New("en", map[string]map[string]string{"en": {"NotFound": "Missing"}, "zh": {"NotFound": "未找到"}})
	if err != nil {
		panic(err)
	}
	locale, _ := c.Negotiate("zh-CN,en;q=0.5")
	ctx := i18n.WithLocale(context.Background(), locale)
	text, _ := c.Text(ctx, "NotFound")
	fmt.Println(text)
	// Output: 未找到
}

func TestParentPreferences(t *testing.T) {
	c, err := i18n.New("en", map[string]map[string]string{"en": {"a": "en"}, "zh": {"a": "zh"}, "zh-Hant": {"a": "zh-Hant"}})
	if err != nil {
		t.Fatal(err)
	}
	for header, want := range map[string]string{
		"zh-Hant-TW":                       "zh-hant",
		"zh-Hant-TW,en;q=0.9":              "zh-hant",
		"zh-TW;q=0.1,en;q=0.5,zh-CN;q=1":   "zh",
		"zh-TW;q=0.5,en;q=0.5,zh-CN;q=0.5": "zh",
		"zh-Hant-TW,zh-Hant;q=0,en;q=0.1":  "en",
		"zh;q=0,zh-TW":                     "", "en;q=0,*;q=0": "", "zh-TW,*;q=0": "zh",
	} {
		if got, ok := c.Negotiate(header); got != want || ok != (want != "") {
			t.Fatal(header, got, ok)
		}
	}
}

func FuzzNegotiate(f *testing.F) {
	c, err := i18n.New("en", map[string]map[string]string{"en": {"a": "en"}, "zh": {"a": "zh"}, "zh-Hant": {"a": "zh-Hant"}})
	if err != nil {
		f.Fatal(err)
	}
	f.Add("zh-Hant-TW, en;q=0.9")
	f.Add("zh;q=0, *;q=0")
	f.Fuzz(func(t *testing.T, header string) {
		tag, ok := c.Negotiate(header)
		if ok != (tag != "") || ok && tag != "en" && tag != "zh" && tag != "zh-hant" {
			t.Fatal(tag, ok)
		}
		if len(header) > 8192 && tag != "en" {
			t.Fatal(tag)
		}
	})
}
