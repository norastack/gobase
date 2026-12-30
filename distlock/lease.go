// Package distlock coordinates tasks with expiring, automatically renewed
// single-owner leases. A lease is not authorization to commit an external write.
// The target resource must independently reject stale writes.
package distlock

import (
	"context"
	"crypto/rand"
	"errors"
	"reflect"
	"regexp"
	"sync"
	"time"
)

var (
	ErrInvalid = errors.New("distlock: invalid backend, key, context or ttl")
	ErrBusy    = errors.New("distlock: already held")
	ErrBackend = errors.New("distlock: backend failure")
	ErrLost    = errors.New("distlock: lease lost")
)

// Backend provides atomic conditional operations. False with nil error means
// contention for Claim, or expired/mismatched ownership for Renew and Drop.
// Implementations must honor cancellation and never log the holder secret.
// Use Acquire rather than invoking these low-level operations directly.
type Backend interface {
	Claim(ctx context.Context, key, holder string, ttl time.Duration) (bool, error)
	Renew(ctx context.Context, key, holder string, ttl time.Duration) (bool, error)
	Drop(ctx context.Context, key, holder string) (bool, error)
}

var keyPattern = regexp.MustCompile("^[A-Za-z0-9_./:-]{1,200}$")

// Lease is one successful acquisition. Do not copy it. Call Release even
// after observing a loss. Done closes both on loss and on voluntary release.
type Lease struct {
	mu                      sync.Mutex
	cancel                  context.CancelFunc
	deadline                time.Time
	watchdog                *time.Timer
	done, stopped, released chan struct{}
	err, releaseErr         error
	releasing               bool
	drop                    func(context.Context) (bool, error)
}

type backendError struct{ cause error }

func (*backendError) Error() string        { return ErrBackend.Error() }
func (e *backendError) Unwrap() error      { return e.cause }
func (*backendError) Is(target error) bool { return target == ErrBackend }

// Acquire attempts once. Keys contain 1-200 ASCII letters, digits, _, ., /,
// : or -. TTL must be between one second and 24 hours, in whole milliseconds.
// ctx bounds only acquisition. Use a fresh context to release the lease.
func Acquire(ctx context.Context, b Backend, key string, ttl time.Duration) (*Lease, error) {
	if ctx == nil || b == nil || !keyPattern.MatchString(key) ||
		ttl < time.Second || ttl > 24*time.Hour || ttl%time.Millisecond != 0 {
		return nil, ErrInvalid
	}
	if v := reflect.ValueOf(b); v.Kind() == reflect.Pointer && v.IsNil() {
		return nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	token := rand.Text()
	// Account for request transit time and leave a safety margin before expiry.
	start := time.Now()
	deadline := start.Add(ttl * 9 / 10)
	attempt, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	ok, err := b.Claim(attempt, key, token, ttl)
	expired := attempt.Err()
	if end, ok := attempt.Deadline(); expired == nil && ok && !time.Now().Before(end) {
		// The caller's deadline may precede our lease budget. Its timer can
		// run after the I/O completion, so check the clock as well.
		expired = context.DeadlineExceeded
	}
	if expired != nil {
		return nil, &backendError{errors.Join(expired, err)}
	}
	if err != nil {
		return nil, &backendError{err}
	}
	if !ok {
		return nil, ErrBusy
	}

	life, stop := context.WithCancel(context.Background())
	l := &Lease{
		cancel: stop, deadline: deadline, done: make(chan struct{}),
		stopped: make(chan struct{}), released: make(chan struct{}),
		drop: func(ctx context.Context) (bool, error) { return b.Drop(ctx, key, token) },
	}
	l.mu.Lock()
	l.watchdog = time.AfterFunc(time.Until(deadline), l.expire)
	l.mu.Unlock()
	go l.maintain(life, b, key, token, ttl, start)
	return l, nil
}

func (l *Lease) maintain(life context.Context, b Backend, key, token string, ttl time.Duration, start time.Time) {
	defer close(l.stopped)
	timer := time.NewTimer(time.Until(start.Add(ttl / 3)))
	defer timer.Stop()
	for {
		select {
		case <-life.Done():
			return
		case <-timer.C:
		}
		l.mu.Lock()
		if l.expiredLocked() {
			l.mu.Unlock()
			return
		}
		deadline := l.deadline
		l.mu.Unlock()
		began := time.Now()
		attempt, cancel := context.WithDeadline(life, deadline)
		ok, err := b.Renew(attempt, key, token, ttl)
		cancel()
		l.mu.Lock()
		if l.expiredLocked() {
			l.mu.Unlock()
			return
		}
		if err != nil || !ok {
			loss := ErrLost
			if err != nil {
				loss = errors.Join(ErrLost, &backendError{err})
			}
			l.finishLocked(loss)
			l.mu.Unlock()
			return
		}
		l.deadline = began.Add(ttl * 9 / 10)
		l.watchdog.Reset(time.Until(l.deadline))
		l.mu.Unlock()
		timer.Reset(time.Until(began.Add(ttl / 3)))
	}
}

func (l *Lease) expire() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.expiredLocked()
}

func (l *Lease) expiredLocked() bool {
	select {
	case <-l.done:
		return true
	default:
	}
	if time.Now().Before(l.deadline) {
		return false
	}
	l.finishLocked(errors.Join(ErrLost, context.DeadlineExceeded))
	return true
}

func (l *Lease) finishLocked(err error) {
	l.err = err
	l.cancel()
	l.watchdog.Stop()
	close(l.done)
}

// Invalidate irreversibly marks this lease lost after an independent ownership
// check fails. Call Release separately to complete conditional cleanup.
func (l *Lease) Invalidate() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.expiredLocked() {
		l.finishLocked(ErrLost)
	}
}

// Done is closed once the lease must no longer be used.
func (l *Lease) Done() <-chan struct{} { return l.done }

// Err returns a terminal error matching ErrLost on loss. Voluntary release
// leaves Err nil; check the result of Release for cleanup failures.
func (l *Lease) Err() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.expiredLocked()
	return l.err
}

// Release cancels renewal, waits for it to exit and conditionally removes the
// lease. The first caller's context controls cleanup. Its result is cached.
// A concurrent waiter can abandon its wait via its own context.
func (l *Lease) Release(ctx context.Context) error {
	if ctx == nil {
		return ErrInvalid
	}
	l.mu.Lock()
	if l.releasing {
		l.mu.Unlock()
		select {
		case <-l.released:
			return l.releaseErr
		default:
		}
		select {
		case <-l.released:
			return l.releaseErr
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	l.releasing = true
	if !l.expiredLocked() {
		l.finishLocked(nil)
	}
	loss := l.err
	l.mu.Unlock()
	err := l.cleanup(ctx)
	l.releaseErr = errors.Join(loss, err)
	close(l.released)
	return l.releaseErr
}

func (l *Lease) cleanup(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-l.stopped:
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ok, err := l.drop(ctx)
	if err != nil {
		return &backendError{err}
	}
	if !ok {
		return ErrLost
	}
	return nil
}
