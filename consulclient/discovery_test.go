package consulclient

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v2/registry"
	"github.com/hashicorp/consul/api"
)

func TestExplicitScope(t *testing.T) {
	clearEnv(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		q := r.URL.Query()
		if q.Get("ns") != "team" || q.Get("partition") != "part" {
			t.Errorf("%s: %v", r.URL.Path, q)
		}
		switch r.URL.Path {
		case "/v1/status/leader":
			_, _ = io.WriteString(w, `"127.0.0.1:8300"`)
		case "/v1/health/service/sample":
			_, _ = io.WriteString(w, `[]`)
		}
	}))
	defer server.Close()
	c := Config{Address: server.Listener.Addr().String(), Scheme: "http", Timeout: time.Second}
	for _, env := range []string{api.HTTPNamespaceEnvName, api.HTTPPartitionEnvName} {
		t.Setenv(env, "other")
		if client, err := Open(t.Context(), c); client != nil || !errors.Is(err, ErrConfig) || requests.Load() != 0 {
			t.Fatal("implicit scope accepted", env, err)
		}
		t.Setenv(env, "")
	}
	t.Setenv(api.HTTPNamespaceEnvName, "other")
	t.Setenv(api.HTTPPartitionEnvName, "other")
	c.Namespace, c.Partition = "team", "part"
	client, err := Open(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	reg, err := NewRegistrar(client.Client, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	i := &registry.ServiceInstance{ID: "a", Name: "sample", Endpoints: []string{"http://a:8080"}}
	if err = reg.Register(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	_, err = reg.GetService(t.Context(), i.Name)
	if err = errors.Join(err, reg.Deregister(t.Context(), i)); err != nil {
		t.Fatal(err)
	}
}

func TestWatchIgnoresReorderedSnapshot(t *testing.T) {
	entry := func(id, version string) *api.ServiceEntry {
		raw, err := json.Marshal(registry.ServiceInstance{ID: id, Name: "sample", Version: version, Endpoints: []string{"http://" + id + ":8080"}})
		if err != nil {
			t.Fatal(err)
		}
		return &api.ServiceEntry{Service: &api.AgentService{ID: id + "-" + version, Address: id, Port: 8080, Meta: map[string]string{instanceKey: string(raw)}}}
	}
	a, b, c := entry("a", "1"), entry("b", "1"), entry("a", "2")
	var calls atomic.Int32
	client := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/status/leader" {
			_, _ = io.WriteString(w, `"127.0.0.1:8300"`)
			return
		}
		w.Header().Set("X-Consul-Index", "17")
		var entries []*api.ServiceEntry
		n := calls.Add(1)
		if n > 1 && r.URL.Query().Get("index") != "17" {
			t.Error("lost blocking index")
		}
		switch n {
		case 1:
			entries = []*api.ServiceEntry{b, c, a}
		case 2:
			entries = []*api.ServiceEntry{a, b, c}
		case 3:
			w.Header().Set("X-Consul-Index", "18")
			entries = []*api.ServiceEntry{c, b}
		default:
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		if err := json.NewEncoder(w).Encode(entries); err != nil {
			t.Error(err)
		}
	})
	reg, err := NewRegistrar(client.Client, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	watch, err := reg.Watch(t.Context(), "sample")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = watch.Stop() }()
	first, err := watch.Next()
	if err != nil || len(first) != 3 || first[0].ID != "a" || first[1].ID != "a" || first[2].ID != "b" {
		t.Fatal(first, err)
	}
	second, err := watch.Next()
	if err != nil || len(second) != 2 || second[0].Version != "2" || second[1].ID != "b" || calls.Load() != 3 {
		t.Fatal("reported reorder or missed change", second, err)
	}
}
