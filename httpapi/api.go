// Package httpapi provides typed request binding and single-write JSON
// responses. It leaves routing, request ownership and DTOs to the application.
package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/norastack/gobase/errorsx"
	"github.com/norastack/gobase/errorsx/httperror"
)

var (
	ErrConfig    = errors.New("httpapi: invalid configuration")
	ErrJSON      = errors.New("httpapi: invalid JSON")
	ErrMediaType = errors.New("httpapi: expected JSON content type")
	ErrTooLarge  = errors.New("httpapi: body too large")
)

// Binder decodes non-body inputs. It must not read the body. Use explicit
// field assignments for path and query values, keeping scope out of the DTO.
type Binder[T any] func(*http.Request, *T) error

// Decoder binds JSON first, then query and path, then validates the complete
// value. A zero MaxBytes selects query/path only. Share only safe callbacks.
// Validate should classify invalid input with errorsx.InvalidArgument.
// Unclassified validation failures are treated as internal errors.
type Decoder[T any] struct {
	MaxBytes           int64
	AllowUnknownFields bool
	Query, Path        Binder[T]
	Validate           func(*T) error
}

// Decode returns the zero value on any failure. Body mode accepts exactly
// one non-null JSON value and requires an application/json or +json type.
func (d Decoder[T]) Decode(r *http.Request) (T, error) {
	var zero, value T
	if d.MaxBytes < 0 || r == nil || d.MaxBytes == 0 && d.Query == nil && d.Path == nil {
		return zero, ErrConfig
	}
	if err := r.Context().Err(); err != nil {
		return zero, err
	}
	if d.MaxBytes > 0 {
		if err := d.decodeJSON(r, &value); err != nil {
			return zero, err
		}
	}
	for _, bind := range []Binder[T]{d.Query, d.Path} {
		if bind == nil {
			continue
		}
		if err := r.Context().Err(); err != nil {
			return zero, err
		}
		if err := bind(r, &value); err != nil {
			return zero, errorsx.Wrap(errorsx.InvalidArgument, "InvalidArgument.Binding", err)
		}
	}
	if err := r.Context().Err(); err != nil {
		return zero, err
	}
	if d.Validate != nil {
		if err := d.Validate(&value); err != nil {
			if e, ok := errorsx.Lookup(err); ok {
				if !errorsx.ValidReason(e.Reason()) {
					return zero, errorsx.WrapKind(e.Kind(), err)
				}
				return zero, errorsx.Wrap(e.Kind(), e.Reason(), err)
			}
			return zero, errorsx.WrapKind(errorsx.Internal, err)
		}
	}
	if err := r.Context().Err(); err != nil {
		return zero, err
	}
	return value, nil
}

func (d Decoder[T]) decodeJSON(r *http.Request, dst *T) error {
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	jsonMedia := media == "application/json" ||
		strings.HasPrefix(media, "application/") && strings.HasSuffix(media, "+json") && len(media) > len("application/+json")
	if err != nil || len(r.Header.Values("Content-Type")) != 1 || !jsonMedia ||
		params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8") {
		return errorsx.Wrap(errorsx.InvalidArgument, "InvalidArgument.MediaType", ErrMediaType)
	}
	if r.Body == nil {
		return errorsx.Wrap(errorsx.InvalidArgument, "InvalidArgument.JSON", ErrJSON)
	}
	if r.ContentLength > d.MaxBytes {
		return errorsx.Wrap(errorsx.InvalidArgument, "InvalidArgument.TooLarge", ErrTooLarge)
	}
	body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, d.MaxBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return errorsx.Wrap(errorsx.InvalidArgument, "InvalidArgument.TooLarge", ErrTooLarge)
		}
		return errorsx.Wrap(errorsx.InvalidArgument, "InvalidArgument.Read", err)
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if !d.AllowUnknownFields {
		dec.DisallowUnknownFields()
	}
	if !utf8.Valid(body) || bytes.Equal(bytes.TrimSpace(body), []byte("null")) || dec.Decode(dst) != nil || dec.Decode(new(json.RawMessage)) != io.EOF {
		return errorsx.Wrap(errorsx.InvalidArgument, "InvalidArgument.JSON", ErrJSON)
	}
	return nil
}

// WriteJSON marshals before committing the response. An error after commit
// is returned to the caller and must not trigger a second write.
func WriteJSON[T any](w http.ResponseWriter, code int, value T) error {
	if code < 200 || code > 599 || code == http.StatusNoContent || code == http.StatusResetContent || code == http.StatusNotModified {
		return ErrConfig
	}
	buf, err := json.Marshal(value)
	if err != nil {
		return err
	}
	w.Header().Del("Content-Length")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	n, err := w.Write(buf)
	if err == nil && n != len(buf) {
		return io.ErrShortWrite
	}
	return err
}

// WriteError uses the supplied mapper for business errors and fixed HTTP
// responses for this package's payload limit and media type failures.
func WriteError(w http.ResponseWriter, m httperror.Mapper, err error) error {
	if err == nil {
		return httperror.ErrNoError
	}
	response := m.Map(err)
	if c, ok := errorsx.Lookup(err); ok && c.Kind() == errorsx.InvalidArgument {
		switch {
		case c.Reason() == "InvalidArgument.TooLarge" && errors.Is(err, ErrTooLarge):
			response = httperror.Response{Status: http.StatusRequestEntityTooLarge, Code: "TooLarge", Message: http.StatusText(http.StatusRequestEntityTooLarge)}
		case c.Reason() == "InvalidArgument.MediaType" && errors.Is(err, ErrMediaType):
			response = httperror.Response{Status: http.StatusUnsupportedMediaType, Code: "UnsupportedMediaType", Message: http.StatusText(http.StatusUnsupportedMediaType)}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	return WriteJSON(w, response.Status, response)
}
