package consulclient

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-kratos/kratos/v2/registry"
	"github.com/hashicorp/consul/api"
)

var (
	ErrRegistration = errors.New("consulclient: registration failed")
	ErrConflict     = errors.New("consulclient: registrar already used")
	ErrDiscovery    = errors.New("consulclient: discovery failed")
	ErrLost         = errors.New("consulclient: TTL update failed")
	ErrOwner        = errors.New("consulclient: registration not owned")
	ErrDeregister   = errors.New("consulclient: deregistration failed")
)

var serviceName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9-]{0,62}$")

const instanceKey = "gobase_instance"

// Registrar is single-use. Each registration receives a fresh agent-side ID,
// independent of the public instance ID. The client remains caller-owned.
type Registrar struct {
	completed, removed chan struct{}
	release            sync.Once

	client          *api.Client
	ttl             time.Duration
	mu              sync.Mutex
	used            bool
	id, name, owner string
	stop            context.CancelFunc
	done            chan struct{}
	lost            atomic.Bool
	closeErr        error
}

var _ registry.Registrar = (*Registrar)(nil)

// NewRegistrar selects a whole-second TTL between 3 seconds and 24 hours.
func NewRegistrar(client *api.Client, ttl time.Duration) (*Registrar, error) {
	if client == nil || ttl < 3*time.Second || ttl > 24*time.Hour || ttl%time.Second != 0 {
		return nil, ErrConfig
	}
	return &Registrar{client: client, ttl: ttl, done: make(chan struct{}), completed: make(chan struct{}), removed: make(chan struct{})}, nil
}

func endpoint(i *registry.ServiceInstance) (string, int, error) {
	if i == nil || i.ID == "" || !serviceName.MatchString(i.Name) || len(i.Endpoints) == 0 {
		return "", 0, ErrConfig
	}
	var host string
	var port int
	for n, addr := range i.Endpoints {
		u, err := url.Parse(addr)
		if err != nil || u.Scheme == "" || u.Hostname() == "" || u.User != nil {
			return "", 0, ErrConfig
		}
		p, err := strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || p == 0 {
			return "", 0, ErrConfig
		}
		if n == 0 {
			host, port = u.Hostname(), int(p)
		}
	}
	return host, port, nil
}

// Register announces the first endpoint in Consul and retains the complete
// instance in service metadata. No entry is marked passing until TTL update.
func (r *Registrar) Register(ctx context.Context, i *registry.ServiceInstance) error {
	host, port, err := endpoint(i)
	if err != nil {
		return err
	}
	data, err := json.Marshal(i)
	if err != nil || len(data) > 512 {
		return ErrConfig
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	if r.used {
		r.mu.Unlock()
		return ErrConflict
	}
	r.used = true
	r.mu.Unlock()
	defer close(r.completed)
	ctx, cancel := context.WithTimeout(ctx, r.ttl)
	defer cancel()
	if err := ctx.Err(); err != nil {
		close(r.done)
		return err
	}
	r.owner = "gobase-" + rand.Text()
	reg := &api.AgentServiceRegistration{
		ID: r.owner, Name: i.Name, Address: host, Port: port, Meta: map[string]string{instanceKey: string(data)},
		Check: &api.AgentServiceCheck{CheckID: r.owner, TTL: r.ttl.String(), DeregisterCriticalServiceAfter: max(time.Minute, r.ttl*2).String()},
	}
	err = r.client.Agent().ServiceRegisterOpts(reg, api.ServiceRegisterOpts{}.WithContext(ctx))
	if err == nil {
		err = r.heartbeat(ctx)
	}
	if err != nil || ctx.Err() != nil {
		close(r.done)
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), min(r.ttl, 3*time.Second))
		defer stop()
		// Only this randomly generated key can be affected even if the agent
		// accepted the request but its response was lost.
		return errors.Join(ErrRegistration, ctx.Err(), r.remove(cleanup))
	}
	r.name, r.id = i.Name, i.ID
	run, stop := context.WithCancel(context.Background())
	r.stop = stop
	go r.renew(run)
	return nil
}

func (r *Registrar) heartbeat(ctx context.Context) error {
	return r.client.Agent().UpdateTTLOpts(r.owner, "", api.HealthPassing, (&api.QueryOptions{}).WithContext(ctx))
}

func (r *Registrar) renew(ctx context.Context) {
	defer close(r.done)
	ticker := time.NewTicker(r.ttl / 3)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			attempt, cancel := context.WithTimeout(ctx, r.ttl/3)
			err := r.heartbeat(attempt)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					r.lost.Store(true)
				}
				return
			}
		}
	}
}

// Done closes when renewal ends or registration has failed.
func (r *Registrar) Done() <-chan struct{} { return r.done }

// Err reports a failed background TTL update.
func (r *Registrar) Err() error {
	if r.lost.Load() {
		return ErrLost
	}
	return nil
}

func (r *Registrar) remove(ctx context.Context) error {
	if err := r.client.Agent().ServiceDeregisterOpts(r.owner, (&api.QueryOptions{}).WithContext(ctx)); err != nil {
		return errors.Join(ErrDeregister, ctx.Err())
	}
	return nil
}

// Deregister stops TTL updates and removes only this registrar's agent ID.
func (r *Registrar) Deregister(ctx context.Context, i *registry.ServiceInstance) error {
	r.mu.Lock()
	used := r.used
	r.mu.Unlock()
	if !used || i == nil {
		return ErrOwner
	}
	// The acquisition publishes its outcome via completed. No network
	// operation runs under the state mutex.
	select {
	case <-r.completed:
	default:
		select {
		case <-r.completed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if r.stop == nil || r.name != i.Name || r.id != i.ID {
		return ErrOwner
	}
	r.release.Do(func() {
		r.stop()
		go func() {
			defer close(r.removed)
			<-r.done
			remove, cancel := context.WithTimeout(ctx, r.ttl)
			defer cancel()
			r.closeErr = r.remove(remove)
		}()
	})
	select {
	case <-r.removed:
		return r.closeErr
	default:
	}
	select {
	case <-r.removed:
		return r.closeErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

// GetService discovers passing instances registered with this adapter.
// Results are sorted by public ID. Foreign registrations without the
// adapter's metadata are skipped.
func (r *Registrar) GetService(ctx context.Context, name string) ([]*registry.ServiceInstance, error) {
	instances, _, err := r.snapshot(ctx, name, 0)
	return instances, err
}

func (r *Registrar) snapshot(ctx context.Context, name string, index uint64) ([]*registry.ServiceInstance, uint64, error) {
	if !serviceName.MatchString(name) {
		return nil, 0, ErrConfig
	}
	query := &api.QueryOptions{WaitIndex: index}
	if index > 0 {
		query.WaitTime = time.Second
	}
	entries, meta, err := r.client.Health().Service(name, "", true, query.WithContext(ctx))
	if err != nil {
		return nil, 0, errors.Join(ErrDiscovery, ctx.Err())
	}
	type record struct {
		instance *registry.ServiceInstance
		raw      string
	}
	var records []record
	for _, entry := range entries {
		if entry == nil || entry.Service == nil {
			continue
		}
		raw, ok := entry.Service.Meta[instanceKey]
		if !ok {
			continue
		}
		i := new(registry.ServiceInstance)
		if len(raw) > 512 || json.Unmarshal([]byte(raw), i) != nil || i.Name != name {
			return nil, 0, ErrDiscovery
		}
		host, p, err := endpoint(i)
		if err != nil || host != entry.Service.Address || p != entry.Service.Port {
			return nil, 0, ErrDiscovery
		}
		records = append(records, record{i, raw})
	}
	// Consul can reorder the same snapshot. Two registrations can also
	// temporarily share a public ID during replacement.
	slices.SortFunc(records, func(a, b record) int {
		if order := cmp.Compare(a.instance.ID, b.instance.ID); order != 0 {
			return order
		}
		return cmp.Compare(a.raw, b.raw)
	})
	var out []*registry.ServiceInstance
	if len(records) > 0 {
		out = make([]*registry.ServiceInstance, len(records))
		for j, record := range records {
			out[j] = record.instance
		}
	}
	return out, meta.LastIndex, nil
}
