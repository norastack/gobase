package httperror_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/norastack/gobase/errorsx"
	"github.com/norastack/gobase/errorsx/httperror"
)

func TestDefaultMapping(t *testing.T) {
	var m httperror.Mapper
	if m.Map(nil).Status != 0 || !errors.Is(m.Write(nil, nil), httperror.ErrNoError) {
		t.Fatal("nil error")
	}
	for kind, status := range map[errorsx.Kind]int{
		errorsx.InvalidArgument: 400, errorsx.Unauthenticated: 401, errorsx.PermissionDenied: 403,
		errorsx.NotFound: 404, errorsx.AlreadyExists: 409, errorsx.Conflict: 409, errorsx.FailedPrecondition: 412,
		errorsx.ResourceExhausted: 429, errorsx.Canceled: 408, errorsx.DeadlineExceeded: 504,
		errorsx.Unavailable: 503, errorsx.Unimplemented: 501, errorsx.Internal: 500, errorsx.Unknown: 500,
	} {
		r := m.Map(errorsx.New(kind, "SYNTHETIC"))
		if r.Status != status || r.Message != http.StatusText(status) || r.Code == "SYNTHETIC" {
			t.Fatal(r)
		}
	}
	if r := m.Map(errors.New("SYNTHETIC")); r.Code != "Internal" || r.Status != 500 {
		t.Fatal(r)
	}
}

type failedWriter struct{ http.ResponseWriter }

func (failedWriter) Write([]byte) (int, error) { return 0, http.ErrAbortHandler }

func TestApproved(t *testing.T) {
	e := httperror.Entry{Kind: errorsx.Conflict, Reason: "Document.Conflict", Message: "Refresh and try again"}
	for _, entries := range [][]httperror.Entry{{e, e}, {{Kind: errorsx.Internal, Reason: "Internal", Message: "forbidden"}}, {{Kind: errorsx.Conflict, Reason: "bad reason", Message: "ok"}}, {{Kind: errorsx.Conflict, Reason: "Bad"}}} {
		if _, err := httperror.New(entries...); !errors.Is(err, httperror.ErrEntry) {
			t.Fatal(err)
		}
	}
	m, err := httperror.New(e)
	if err != nil {
		t.Fatal(err)
	}
	if m.Map(errorsx.New(errorsx.InvalidArgument, e.Reason)).Message == e.Message {
		t.Fatal("kind mismatch")
	}
	cause := fmt.Errorf("SYNTHETIC: %w", errorsx.Wrap(e.Kind, e.Reason, errors.New("SYNTHETIC")))
	if err := m.Write(failedWriter{httptest.NewRecorder()}, cause); !errors.Is(err, http.ErrAbortHandler) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			w := httptest.NewRecorder()
			w.Header().Set("Content-Length", "1")
			err := m.Write(w, cause)
			if err != nil || w.Code != 409 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Length") != "" ||
				strings.TrimSpace(w.Body.String()) != `{"code":"Document.Conflict","message":"Refresh and try again"}` {
				t.Error("unsafe body")
			}
		})
	}
	wg.Wait()
}

func ExampleMapper_Write() {
	m, err := httperror.New(httperror.Entry{Kind: errorsx.NotFound, Reason: "Item.Missing", Message: "未找到资源"})
	if err != nil {
		panic(err)
	}
	w := httptest.NewRecorder()
	if err := m.Write(w, errorsx.New(errorsx.NotFound, "Item.Missing")); err != nil {
		panic(err)
	}
	fmt.Println(w.Code, w.Body.String())
	// Output: 404 {"code":"Item.Missing","message":"未找到资源"}
}
