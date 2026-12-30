package id

import (
	"context"
	"errors"
	"sync"
	"time"
)

var (
	ErrNodeInUse = errors.New("id: node already in use")
	ErrClosed    = errors.New("id: numeric generator closed")
	ErrClock     = errors.New("id: clock moved backwards or outside epoch")
	ErrCapacity  = errors.New("id: sequence exhausted for this millisecond")
)

const (
	epochMillis int64 = 1735689600000 // 2025-01-01 UTC
	maxNode           = 1023
	maxSequence       = 4095
)

type nodeState struct {
	mu       sync.Mutex
	owner    *Numeric
	last     int64
	sequence uint16
}

// Keep the high-water mark across Close and reopen in this process.
var nodes [maxNode + 1]nodeState

// Numeric is a per-node generator. The application must reserve a unique
// node externally across processes and restarts. Use a pointer; do not copy.
type Numeric struct {
	node  uint16
	state *nodeState
	now   func() time.Time
}

// NewNumeric leases a node in [1,1023] exclusively in this process.
// The lease is held until Close. There is no implicit machine identifier.
func NewNumeric(node uint16) (*Numeric, error) {
	if node == 0 || node > maxNode {
		return nil, ErrConfig
	}
	return reserve(node, &nodes[node], time.Now)
}

func reserve(node uint16, state *nodeState, now func() time.Time) (*Numeric, error) {
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.owner != nil {
		return nil, ErrNodeInUse
	}
	g := &Numeric{node: node, state: state, now: now}
	state.owner = g
	return g, nil
}

// Next generates a positive 63-bit value with 41 elapsed milliseconds bits,
// 10 node bits and 12 sequence bits. Capacity and clock errors never block.
func (g *Numeric) Next(ctx context.Context) (int64, error) {
	state := g.state
	if state == nil {
		return 0, ErrClosed
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if state.owner != g {
		return 0, ErrClosed
	}
	now := g.now().UnixMilli()
	if now < epochMillis || now >= epochMillis+1<<41 || now < state.last {
		return 0, ErrClock
	}
	if now == state.last {
		if state.sequence >= maxSequence {
			return 0, ErrCapacity
		}
		state.sequence++
	} else {
		state.sequence = 0
		state.last = now
	}
	return (now-epochMillis)<<22 | int64(g.node)<<12 | int64(state.sequence), nil
}

// Close releases the process-local reservation. It is safe to repeat.
func (g *Numeric) Close() error {
	state := g.state
	if state == nil {
		return nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.owner == g {
		state.owner = nil
	}
	return nil
}
