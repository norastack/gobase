package etcdclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-kratos/kratos/v2/registry"
	clientv3 "go.etcd.io/etcd/client/v3"
)

var (
	ErrConflict     = errors.New("etcdclient: instance already registered")
	ErrRegistration = errors.New("etcdclient: registration failed")
	ErrDiscovery    = errors.New("etcdclient: discovery failed")
	ErrLost         = errors.New("etcdclient: lease lost")
	ErrOwner        = errors.New("etcdclient: registration not owned")
)

var segment = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$")

// Registrar owns at most one lease, not its client. Use one registrar per
// startup. A failed acquisition never overwrites a previous registration.
type Registrar struct {
	completed, removed chan struct{}
	release            sync.Once

	client   *clientv3.Client
	prefix   string
	ttl      time.Duration
	mu       sync.Mutex
	id, name string
	lease    clientv3.LeaseID
	used     bool
	stop     context.CancelFunc
	done     chan struct{}
	lost     atomic.Bool
	closeErr error
}

var _ registry.Registrar = (*Registrar)(nil)

// NewRegistrar uses a dedicated absolute key prefix and a 3s to 24h
// whole-second TTL. The caller must keep client alive until deregistration.
func NewRegistrar(client *clientv3.Client, prefix string, ttl time.Duration) (*Registrar, error) {
	if client == nil || !path.IsAbs(prefix) || prefix == "/" || path.Clean(prefix) != prefix || ttl < 3*time.Second || ttl > 24*time.Hour || ttl%time.Second != 0 {
		return nil, ErrConfig
	}
	for part := range strings.SplitSeq(prefix[1:], "/") {
		if !segment.MatchString(part) {
			return nil, ErrConfig
		}
	}
	return &Registrar{client: client, prefix: prefix + "/", ttl: ttl, done: make(chan struct{}), completed: make(chan struct{}), removed: make(chan struct{})}, nil
}

func valid(i *registry.ServiceInstance) bool {
	if i == nil || !segment.MatchString(i.Name) || !segment.MatchString(i.ID) || len(i.Endpoints) == 0 {
		return false
	}
	for _, address := range i.Endpoints {
		u, err := url.Parse(address)
		if err != nil || u.Scheme == "" || u.Hostname() == "" || u.User != nil {
			return false
		}
	}
	return true
}

// Register atomically creates the key if absent. The acquisition context
// does not own renewal. If the outcome is uncertain only our lease is revoked.
func (r *Registrar) Register(ctx context.Context, instance *registry.ServiceInstance) error {
	if !valid(instance) {
		return ErrConfig
	}
	body, err := json.Marshal(instance)
	if err != nil || len(body) > 64<<10 {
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
	if err = ctx.Err(); err != nil {
		close(r.done)
		return err
	}
	grant, err := r.client.Grant(ctx, int64(r.ttl/time.Second))
	if err != nil {
		close(r.done)
		return errors.Join(ErrRegistration, ctx.Err())
	}
	fail := func(primary error) error {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), min(r.ttl, time.Second*3))
		defer stop()
		close(r.done)
		if _, e := r.client.Revoke(cleanup, grant.ID); e != nil {
			return errors.Join(primary, ErrClose)
		}
		return primary
	}
	key := r.prefix + instance.Name + "/" + instance.ID
	resp, err := r.client.Txn(ctx).If(clientv3.Compare(clientv3.Version(key), "=", 0)).
		Then(clientv3.OpPut(key, string(body), clientv3.WithLease(grant.ID))).Commit()
	if err != nil {
		return fail(errors.Join(ErrRegistration, ctx.Err()))
	}
	if !resp.Succeeded {
		return fail(ErrConflict)
	}
	run, stop := context.WithCancel(r.client.Ctx())
	updates, err := r.client.KeepAlive(run, grant.ID)
	if err != nil || ctx.Err() != nil {
		stop()
		return fail(errors.Join(ErrRegistration, ctx.Err()))
	}
	r.id, r.name, r.lease, r.stop = instance.ID, instance.Name, grant.ID, stop
	go func() {
		defer close(r.done)
		defer stop()
		for {
			select {
			case <-run.Done():
				if r.client.Ctx().Err() != nil {
					r.lost.Store(true)
				}
				return
			case v, ok := <-updates:
				if !ok || v == nil || v.TTL <= 0 {
					if run.Err() == nil || r.client.Ctx().Err() != nil {
						r.lost.Store(true)
					}
					return
				}
			}
		}
	}()
	return nil
}

// Done closes after a registration attempt fails or renewal ends.
func (r *Registrar) Done() <-chan struct{} { return r.done }

// Err reports abnormal loss of the renewal stream.
func (r *Registrar) Err() error {
	if r.lost.Load() {
		return ErrLost
	}
	return nil
}

// Deregister cancels renewal and revokes only the lease acquired by Register.
// A replacement key on another lease remains untouched.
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
			if _, err := r.client.Revoke(remove, r.lease); err != nil {
				r.closeErr = errors.Join(ErrClose, remove.Err())
			}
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

// GetService performs a consistent snapshot lookup under the same prefix.
// Malformed or unleased records fail closed.
func (r *Registrar) GetService(ctx context.Context, name string) ([]*registry.ServiceInstance, error) {
	instances, _, err := r.snapshot(ctx, name)
	return instances, err
}

func (r *Registrar) snapshot(ctx context.Context, name string) ([]*registry.ServiceInstance, int64, error) {
	if !segment.MatchString(name) {
		return nil, 0, ErrConfig
	}
	prefix := r.prefix + name + "/"
	res, err := r.client.Get(ctx, prefix, clientv3.WithPrefix())
	if err != nil {
		return nil, 0, errors.Join(ErrDiscovery, ctx.Err())
	}
	out := make([]*registry.ServiceInstance, 0, len(res.Kvs))
	for _, kv := range res.Kvs {
		i := new(registry.ServiceInstance)
		if kv.Lease == 0 || json.Unmarshal(kv.Value, i) != nil || !valid(i) || i.Name != name || prefix+i.ID != string(kv.Key) {
			return nil, 0, ErrDiscovery
		}
		out = append(out, i)
	}
	return out, res.Header.Revision, nil
}
