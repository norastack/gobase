package httpclient_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/norastack/gobase/httpclient"
)

type trip func(*http.Request) (*http.Response, error)

func (f trip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func ExampleWithHeaders() {
	next := trip(func(r *http.Request) (*http.Response, error) {
		fmt.Println(r.Header.Get("Kubectl-Command"))
		return &http.Response{StatusCode: 204, Body: http.NoBody, Request: r}, nil
	})
	headers := http.Header{"Kubectl-Command": {"resource.show"}}
	tr, err := httpclient.WithHeaders(next, "https://service.example", headers)
	if err != nil {
		panic(err)
	}
	resp, err := (&http.Client{Transport: tr}).Get("https://service.example/resources")
	if err != nil {
		panic(err)
	}
	if err := resp.Body.Close(); err != nil {
		panic(err)
	}
	// Output: resource.show
}

func TestConfiguration(t *testing.T) {
	h := http.Header{"X-Client": {"tool"}}
	var nilTrip trip
	if _, err := httpclient.WithHeaders(nilTrip, "https://service.example", h); err != httpclient.ErrConfig {
		t.Fatal(err)
	}
	for _, base := range []string{"", "http://user@host", "http://a/b", "http://a:0", "file://host", "http://host?", "http://host#fragment"} {
		if _, err := httpclient.WithHeaders(http.DefaultTransport, base, h); err != httpclient.ErrConfig {
			t.Fatal(base, err)
		}
	}
	for _, headers := range []http.Header{nil, {"Authorization": {"bad"}}, {"X-Client": {"a\rb"}}, {"X-Client": {"a", "b"}}, {"X-Client": {"a"}, "x-client": {"b"}}} {
		if _, err := httpclient.WithHeaders(http.DefaultTransport, "https://a", headers); err != httpclient.ErrConfig {
			t.Fatal(err)
		}
	}
}

func TestCopy(t *testing.T) {
	h := http.Header{"X-Client": {"cli"}, "X-Request-Id": {"default"}}
	request, err := http.NewRequest("GET", "https://service.example/path", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Request-Id", "original")
	tr, err := httpclient.WithHeaders(trip(func(r *http.Request) (*http.Response, error) {
		if r == request || r.URL == request.URL || r.Header.Get("X-Client") != "cli" {
			t.Error("not copied")
		}
		if want := r.Header.Get("X-Request-Id"); want != "original" && want != "default" {
			t.Error(want)
		}
		r.Header.Set("X-Client", "modified")
		r.Header.Set("X-Request-Id", "changed")
		r.URL.Path = "modified"
		return nil, r.Context().Err()
	}), "https://SERVICE.example:443", h)
	if err != nil {
		t.Fatal(err)
	}
	h["X-Client"][0] = "changed"
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	request = request.WithContext(ctx)
	var wg sync.WaitGroup
	for range 60 {
		wg.Go(func() {
			if _, err := tr.RoundTrip(request); err != context.Canceled {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if request.Header.Get("X-Request-Id") != "original" || request.Header.Get("X-Client") != "" || request.URL.Path != "/path" {
		t.Fatal("mutated original")
	}
	request.Header = nil
	if _, err := tr.RoundTrip(request); err != context.Canceled || request.Header != nil {
		t.Fatal(err)
	}
}

type body struct {
	io.Reader
	closed bool
}

func (b *body) Close() error { b.closed = true; return nil }

func TestRedirect(t *testing.T) {
	var reached atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Store(true) }))
	defer other.Close()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Client") != "probe" {
			t.Error("missing metadata")
		}
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/next", http.StatusFound)
			return
		}
		http.Redirect(w, r, other.URL, http.StatusFound)
	}))
	defer local.Close()
	tr, err := httpclient.WithHeaders(http.DefaultTransport, local.URL, http.Header{"X-Client": {"probe"}})
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: tr}
	defer client.CloseIdleConnections()
	if _, err := client.Get(local.URL); !errors.Is(err, httpclient.ErrOrigin) || reached.Load() {
		t.Fatal(err)
	}
	reader := &body{Reader: strings.NewReader("data")}
	req, err := http.NewRequest("POST", local.URL, reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "different.example"
	if _, err := tr.RoundTrip(req); err != httpclient.ErrOrigin || !reader.closed {
		t.Fatal(err)
	}
}

func TestIPv6(t *testing.T) {
	next := trip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
	})
	for _, base := range []string{"https://[2001:0db8::1]", "https://[2001:0db8::1]:443"} {
		tr, err := httpclient.WithHeaders(next, base, http.Header{"X-Client": {"probe"}})
		if err != nil {
			t.Fatal(err)
		}
		for _, url := range []string{"https://[2001:db8::1]", "https://[2001:0db8::1]:443/path", "https://[2001:db8::1]:443"} {
			resp, err := (&http.Client{Transport: tr}).Get(url)
			if err != nil {
				t.Fatal(url, err)
			}
			if err := resp.Body.Close(); err != nil {
				t.Fatal(err)
			}
		}
		for _, url := range []string{"https://[2001:db8::2]", "https://[2001:db8::1]:8443", "http://[2001:db8::1]:443"} {
			if _, err := (&http.Client{Transport: tr}).Get(url); !errors.Is(err, httpclient.ErrOrigin) {
				t.Fatal(url, err)
			}
		}
	}
}
