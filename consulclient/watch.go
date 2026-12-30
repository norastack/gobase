package consulclient

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"

	"github.com/go-kratos/kratos/v2/registry"
)

var _ registry.Discovery = (*Registrar)(nil)

type watcher struct {
	r     *Registrar
	ctx   context.Context
	stop  context.CancelFunc
	name  string
	mu    sync.Mutex
	index uint64
	last  []byte
}

// Watch uses Consul blocking health queries. Configure an HTTP timeout
// greater than the one-second query wait. The first Next waits for a
// non-empty set. Later calls also report a transition to an empty set.
func (r *Registrar) Watch(ctx context.Context, name string) (registry.Watcher, error) {
	if !serviceName.MatchString(name) {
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
		items, index, err := w.r.snapshot(w.ctx, w.name, w.index)
		if err != nil {
			return nil, err
		}
		// Reset after an index rollback. Never repeatedly request index zero
		// on an empty catalog as it disables blocking queries.
		if index < w.index {
			w.index = 0
		} else {
			w.index = max(index, 1)
		}
		if len(items) == 0 && w.last == nil {
			continue
		}
		data, err := json.Marshal(items)
		if err != nil {
			return nil, ErrDiscovery
		}
		if bytes.Equal(data, w.last) {
			continue
		}
		w.last = data
		return items, nil
	}
}
