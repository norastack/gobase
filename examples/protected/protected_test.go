// Package protected demonstrates an authenticated loopback API with lifecycle,
// readiness, private instrumentation and a separate authorization decision.
package protected

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/norastack/gobase/authn"
	"github.com/norastack/gobase/authn/jwt"
	"github.com/norastack/gobase/authz"
	"github.com/norastack/gobase/errorsx"
	"github.com/norastack/gobase/errorsx/httperror"
	"github.com/norastack/gobase/health"
	"github.com/norastack/gobase/httpserver"
	"github.com/norastack/gobase/metrics"
)

func readDocument(verifier authn.Verifier, permissions authz.Evaluator) http.HandlerFunc {
	var messages httperror.Mapper
	return func(w http.ResponseWriter, r *http.Request) {
		raw, err := authn.Bearer(r.Header.Values("Authorization")...)
		var p authn.Principal
		if err == nil {
			p, err = verifier.Verify(r.Context(), raw)
		}
		if errors.Is(err, authn.ErrUnavailable) {
			_ = messages.Write(w, errorsx.Wrap(errorsx.Unavailable, "Identity.Unavailable", err))
			return
		}
		if err != nil {
			w.Header().Set("WWW-Authenticate", "Bearer")
			_ = messages.Write(w, errorsx.Wrap(errorsx.Unauthenticated, "Identity.Required", err))
			return
		}
		decision, err := permissions.Decide(r.Context(), authz.Request{
			Subject: p.Subject, Namespace: "docs", Kind: "document", Name: r.PathValue("name"), Action: "read",
		})
		if err != nil {
			_ = messages.Write(w, errorsx.Wrap(errorsx.Unavailable, "Policy.Unavailable", err))
			return
		}
		if !decision.Allowed {
			_ = messages.Write(w, errorsx.New(errorsx.PermissionDenied, "Policy.Denied"))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func TestProtectedEndpoint(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	pub, priv, err := ed25519.GenerateKey(nil)
	check(err)
	cfg := jwt.Config{Issuer: "test", Audience: "documents", Purpose: "access", TTL: time.Minute}
	signer, err := jwt.NewSigner(cfg, priv)
	check(err)
	revocations, err := authn.NewMemoryRevocations(10, nil)
	check(err)
	verifier, err := jwt.NewVerifier(cfg, pub, jwt.Revocation{Store: revocations, Timeout: time.Second})
	check(err)
	permissions, err := authz.New(authz.Policy{Version: 1, Rules: []authz.Rule{{
		Namespace: "docs", Kind: "document", Name: "guide", Subject: "reader", Action: "read", Effect: authz.Allow,
	}}})
	check(err)
	probes, err := health.New(health.Config{})
	check(err)
	registry := metrics.NewRegistry()
	stats, err := metrics.NewHTTP(registry, metrics.HTTPConfig{Routes: []string{"/documents/{name}"}})
	check(err)
	mux := http.NewServeMux()
	mux.Handle("GET /documents/{name}", stats.Middleware(readDocument(verifier, permissions)))
	mux.Handle("GET /readyz", probes)
	endpoint, err := httpserver.New(&http.Server{Addr: "127.0.0.1:0", Handler: mux, ReadHeaderTimeout: time.Second}, "tcp4")
	check(err)
	check(endpoint.Start(ctx))
	defer func() {
		probes.Drain()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := errors.Join(endpoint.Stop(shutdown), stats.Close(), probes.Stop(shutdown)); err != nil {
			t.Error(err)
		}
		select {
		case <-endpoint.Done():
		case <-shutdown.Done():
			t.Error("server did not stop")
		}
	}()
	client := http.Client{Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	expect := func(path, raw string, status int) {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+endpoint.Addr()+path, nil)
		check(err)
		if raw != "" {
			r.Header.Set("Authorization", "Bearer "+raw)
		}
		response, err := client.Do(r)
		check(err)
		defer func() { check(response.Body.Close()) }()
		body, err := io.ReadAll(response.Body)
		check(err)
		if response.StatusCode != status || raw != "" && strings.Contains(string(body), raw) {
			t.Errorf("unexpected response for %s: %d", path, response.StatusCode)
		}
	}
	expect("/readyz", "", 503)
	probes.SetReady(true)
	expect("/readyz", "", 200)
	raw, err := signer.Issue(ctx, "reader")
	check(err)
	expect("/documents/guide", "", 401)
	expect("/documents/private", raw, 403)
	expect("/documents/guide", raw, 204)
	check(verifier.Revoke(ctx, raw))
	expect("/documents/guide", raw, 401)
	probes.Drain()
	expect("/readyz", "", 503)
	rec := httptest.NewRecorder()
	metrics.Handler(registry).ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	text := rec.Body.String()
	if !strings.Contains(text, `route="/documents/{name}",status="204"} 1`) || strings.Contains(text, "private") || strings.Contains(text, raw) {
		t.Fatal("unexpected metrics")
	}
}
