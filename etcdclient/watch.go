package etcdclient

import (
	"context"
	"errors"
	"sync"

	"github.com/go-kratos/kratos/v2/registry"
	clientv3 "go.etcd.io/etcd/client/v3"
)

var _ registry.Discovery = (*Registrar)(nil)

type watcher struct {
	r        *Registrar
	ctx      context.Context
	stop     context.CancelFunc
	name     string
	mu       sync.Mutex
	revision int64
	sent     bool
}

// Watch follows a single name. The first Next waits for a non-empty
// snapshot. Subsequent calls can return an empty snapshot after deletion.
// Stop the watcher before closing the borrowed etcd client.
func (r *Registrar) Watch(ctx context.Context, name string) (registry.Watcher, error) {
	if !segment.MatchString(name) {
		return nil, ErrConfig
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	return &watcher{r: r, ctx: ctx, stop: cancel, name: name}, nil
}

func (w *watcher) Stop() error { w.stop(); return nil }

func (w *watcher) Next() ([]*registry.ServiceInstance, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for {
		if err := w.ctx.Err(); err != nil {
			return nil, err
		}
		if w.revision > 0 {
			// Resume after the snapshot revision, closing the Get/Watch gap.
			// A compacted history is handled by taking a new snapshot.
			ctx, cancel := context.WithCancel(w.ctx)
			stream := w.r.client.Watch(ctx, w.r.prefix+w.name+"/", clientv3.WithPrefix(), clientv3.WithRev(w.revision+1))
			event, ok := <-stream
			cancel()
			if !ok || event.Err() != nil && event.CompactRevision == 0 {
				return nil, errors.Join(ErrDiscovery, w.ctx.Err())
			}
		}
		result, rev, err := w.r.snapshot(w.ctx, w.name)
		if err != nil {
			return nil, err
		}
		w.revision = rev
		if w.sent || len(result) > 0 {
			w.sent = true
			return result, nil
		}
	}
}
