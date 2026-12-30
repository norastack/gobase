// Package httpclient decorates outgoing requests with fixed non-secret
// metadata, scoped to a single explicitly configured HTTP origin.
package httpclient

import (
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"regexp"
	"strings"

	"github.com/norastack/gobase/netx"
)

var (
	ErrConfig = errors.New("httpclient: invalid transport or metadata")
	ErrOrigin = errors.New("httpclient: origin not allowed")
)

var token = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_./-]{0,127}$`)

type transport struct {
	next    http.RoundTripper
	origin  string
	headers http.Header
}

func origin(u *url.URL) string {
	if u == nil || u.User != nil || u.Opaque != "" || u.Host == "" {
		return ""
	}
	var port uint16
	switch u.Scheme {
	case "http":
		port = 80
	case "https":
		port = 443
	default:
		return ""
	}
	host := u.Host
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		addr, err := netip.ParseAddr(host[1 : len(host)-1])
		if err != nil || !addr.Is6() {
			return ""
		}
		host = addr.String()
	} else if strings.Count(host, ":") > 1 && !strings.HasPrefix(host, "[") {
		return ""
	}
	authority, err := netx.DialAddress(host, port)
	if err != nil {
		return ""
	}
	// Normalize literal IPs after validation and default-port expansion.
	if addr, err := netip.ParseAddrPort(authority); err == nil {
		authority = addr.String()
	}
	return u.Scheme + "://" + strings.ToLower(authority)
}

// WithHeaders copies reviewed static headers and binds the transport to an
// HTTP(S) origin. Existing per-request values win. Every redirect is checked
// again before sending. The delegate must be non-nil and concurrency-safe.
func WithHeaders(next http.RoundTripper, base string, headers http.Header) (http.RoundTripper, error) {
	if next == nil || len(headers) == 0 {
		return nil, ErrConfig
	}
	value := reflect.ValueOf(next)
	switch value.Kind() {
	case reflect.Pointer, reflect.Func, reflect.Chan, reflect.Map, reflect.Slice:
		if value.IsNil() {
			return nil, ErrConfig
		}
	}
	u, err := url.Parse(base)
	if err != nil || origin(u) == "" || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.ForceQuery || strings.Contains(base, "#") {
		return nil, ErrConfig
	}
	copied := make(http.Header, len(headers))
	for key, values := range headers {
		name := http.CanonicalHeaderKey(key)
		switch name {
		case "X-Client", "X-Request-Id", "Kubectl-Command", "Kubectl-Session":
		default:
			return nil, ErrConfig
		}
		if _, ok := copied[name]; ok || len(values) != 1 || !token.MatchString(values[0]) {
			return nil, ErrConfig
		}
		copied.Set(name, values[0])
	}
	return &transport{next: next, origin: origin(u), headers: copied}, nil
}

func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r == nil {
		return nil, ErrOrigin
	}
	if origin(r.URL) != t.origin || r.Host != "" && origin(&url.URL{Scheme: r.URL.Scheme, Host: r.Host}) != t.origin {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, ErrOrigin
	}
	clone := r.Clone(r.Context())
	if clone.Header == nil {
		clone.Header = make(http.Header)
	}
	present := make(map[string]bool, len(clone.Header))
	for key := range clone.Header {
		present[http.CanonicalHeaderKey(key)] = true
	}
	for name, values := range t.headers {
		if !present[name] {
			clone.Header.Set(name, values[0])
		}
	}
	return t.next.RoundTrip(clone)
}

// CloseIdleConnections forwards the optional http.Client cleanup hook.
func (t *transport) CloseIdleConnections() {
	if closer, ok := t.next.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}
