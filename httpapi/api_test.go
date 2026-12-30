package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/norastack/gobase/errorsx"
	"github.com/norastack/gobase/errorsx/httperror"
	"github.com/norastack/gobase/httpapi"
	"github.com/norastack/gobase/validation"
)

type form struct {
	Enabled *bool  `json:"enabled"`
	ID      string `json:"-"`
}

func request(body string) *http.Request {
	r := httptest.NewRequest("POST", "/items/1?q=1", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/problem+json; charset=utf-8")
	r.SetPathValue("id", "1")
	return r
}
func TestDecode(t *testing.T) {
	d := httpapi.Decoder[form]{
		MaxBytes: 32,
		Query:    func(r *http.Request, v *form) error { v.ID = r.URL.Query().Get("q"); return nil },
		Path:     func(r *http.Request, v *form) error { v.ID += r.PathValue("id"); return nil },
		Validate: func(v *form) error { return validation.Validate(validation.Required("enabled", v.Enabled)) },
	}
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			v, e := d.Decode(request(`{"enabled":false}`))
			if e != nil || v.Enabled == nil || *v.Enabled || v.ID != "11" {
				t.Error("precedence")
			}
		})
	}
	wg.Wait()
	for _, body := range []string{"", "null", `{}`, `{"id":"SYNTHETIC"}`, `{"enabled":true}{}`, `{"enabled":null}`, `{"enabled":true}bad`, "\xff"} {
		v, err := d.Decode(request(body))
		if v != (form{}) || err == nil || strings.Contains(err.Error(), "SYNTHETIC") {
			t.Fatal("unsafe binding")
		}
		w := httptest.NewRecorder()
		if err = httpapi.WriteError(w, httperror.Mapper{}, err); err != nil || w.Code != 400 {
			t.Fatal(err)
		}
	}
	d.MaxBytes = 0
	d.Validate = nil
	if v, err := d.Decode(request("no body")); err != nil || v.ID != "11" {
		t.Fatal(v, err)
	}
	d.Path = func(*http.Request, *form) error { return errors.New("SYNTHETIC") }
	if _, err := d.Decode(request("")); err == nil || strings.Contains(err.Error(), "SYNTHETIC") {
		t.Fatal("raw binder error")
	}
}

func TestLimits(t *testing.T) {
	d := httpapi.Decoder[form]{MaxBytes: 2}
	for _, tc := range []struct {
		media string
		size  int64
		code  int
	}{
		{"text/plain", 3, 415}, {"", 3, 415}, {"application/json; charset=us-ascii", 3, 415}, {"application/json", -1, 413}, {"application/json", 3, 413},
	} {
		r := request("{} ")
		r.Header.Set("Content-Type", tc.media)
		r.ContentLength = tc.size
		_, err := d.Decode(r)
		w := httptest.NewRecorder()
		if err == nil || httpapi.WriteError(w, httperror.Mapper{}, err) != nil || w.Code != tc.code {
			t.Fatal(tc, w.Code, err)
		}
	}
	if _, err := d.Decode(request("{}")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.Decode(request("{}").WithContext(ctx)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := (httpapi.Decoder[form]{}).Decode(request("{}")); !errors.Is(err, httpapi.ErrConfig) {
		t.Fatal(err)
	}
}

type shortWriter struct{ http.ResponseWriter }

func (shortWriter) Write([]byte) (int, error) { return 0, nil }
func TestWrite(t *testing.T) {
	w := httptest.NewRecorder()
	if err := httpapi.WriteJSON(w, 204, true); !errors.Is(err, httpapi.ErrConfig) {
		t.Fatal(err)
	}
	if err := httpapi.WriteJSON(w, 200, make(chan int)); err == nil || w.Header().Get("Content-Type") != "" {
		t.Fatal("committed error")
	}
	if err := httpapi.WriteError(w, httperror.Mapper{}, errorsx.New(errorsx.Conflict, "Private")); err != nil || w.Code != 409 || strings.Contains(w.Body.String(), "Private") {
		t.Fatal(err)
	}
	if err := httpapi.WriteJSON(shortWriter{httptest.NewRecorder()}, 200, true); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(err)
	}
}

func ExampleDecoder_Decode() {
	d := httpapi.Decoder[form]{MaxBytes: 128}
	v, err := d.Decode(request(`{"enabled":false}`))
	if err != nil {
		panic(err)
	}
	w := httptest.NewRecorder()
	if err = httpapi.WriteJSON(w, 200, v); err != nil {
		panic(err)
	}
	fmt.Println(w.Body.String())
	// Output: {"enabled":false}
}
