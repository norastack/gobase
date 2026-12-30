// Package schedule runs bounded, instance-local cron jobs. It provides no
// distributed ownership, persistence or exactly-once execution guarantee.
package schedule

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
)

var (
	ErrConfig    = errors.New("schedule: invalid configuration")
	ErrDuplicate = errors.New("schedule: duplicate job")
	ErrMissing   = errors.New("schedule: unknown job")
	ErrState     = errors.New("schedule: invalid lifecycle state")
	ErrBusy      = errors.New("schedule: trigger skipped")
)

// Overlap determines admission when another run of this name is active.
type Overlap uint8

const (
	Skip Overlap = iota
	Parallel
)

// Job uses the configured cron fields or @every with whole seconds.
// Run must honor cancellation and must not wait on its own scheduler's Stop.
type Job struct {
	Name, Spec string
	Overlap    Overlap
	Run        func(context.Context) error
}

// Config requires an explicit location and a positive instance-wide limit.
type Config struct {
	Location      *time.Location
	MaxConcurrent int
	Seconds       bool // Require a leading seconds field on cron expressions.
}

// Snapshot contains detached metadata. Running counts all generations of this
// job name. Counters describe the currently installed definition only.
type Snapshot struct {
	Name, Spec                       string
	Overlap                          Overlap
	Running                          int
	Started, Skipped, Failed, Panics uint64
}

type entry struct {
	job   Job
	id    cron.EntryID
	stats Snapshot
}

// Scheduler is a single-use lifecycle safe for concurrent management requests.
type Scheduler struct {
	cfg      Config
	cron     *cron.Cron
	mu       sync.Mutex
	jobs     map[string]*entry
	running  map[string]int
	total    int
	draining bool
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	wg       sync.WaitGroup
}

// New creates an idle scheduler. Add jobs before or after Start.
func New(cfg Config) (*Scheduler, error) {
	if cfg.Location == nil || cfg.MaxConcurrent <= 0 {
		return nil, ErrConfig
	}
	return &Scheduler{cfg: cfg, cron: cron.New(cron.WithLocation(cfg.Location)), jobs: map[string]*entry{}, running: map[string]int{}, done: make(chan struct{})}, nil
}

var jobName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,96}$`)

// cron accepts empty list items and ignores the rest of ranges beginning
// with a wildcard. Check syntax before delegating names and bounds to cron.
var fieldItem = regexp.MustCompile(`^([0-9]+|[a-zA-Z]{3})(-([0-9]+|[a-zA-Z]{3}))?(/[0-9]+)?$`)
var wildcard = regexp.MustCompile(`^[*?](/[0-9]+)?$`)

func (s *Scheduler) parse(spec string) (cron.Schedule, error) {
	if duration, ok := strings.CutPrefix(spec, "@every "); ok {
		d, err := time.ParseDuration(duration)
		if err != nil || d < time.Second || d%time.Second != 0 {
			return nil, ErrConfig
		}
		return cron.Every(d), nil
	}
	for _, field := range strings.Fields(spec) {
		if wildcard.MatchString(field) {
			continue
		}
		for item := range strings.SplitSeq(field, ",") {
			if !fieldItem.MatchString(item) {
				return nil, ErrConfig
			}
		}
	}
	fields := cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow
	if s.cfg.Seconds {
		fields |= cron.Second
	}
	return cron.NewParser(fields).Parse(spec)
}

// Add installs a new job. Duplicate names never replace existing definitions.
func (s *Scheduler) Add(job Job) error { return s.install(job, false) }

// Update validates before replacing a job. In-flight runs keep the old
// function and remain subject to the overlap and global concurrency limits.
func (s *Scheduler) Update(job Job) error { return s.install(job, true) }

func (s *Scheduler) install(job Job, replace bool) error {
	if !jobName.MatchString(job.Name) || job.Run == nil || job.Overlap > Parallel || len(job.Spec) > 256 || strings.ContainsAny(job.Spec, "=\r\n") {
		return ErrConfig
	}
	plan, err := s.parse(job.Spec)
	if err != nil || plan.Next(time.Now().In(s.cfg.Location)).IsZero() {
		return ErrConfig
	}
	item := &entry{job: job, stats: Snapshot{Name: job.Name, Spec: job.Spec, Overlap: job.Overlap}}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed() {
		return ErrState
	}
	old := s.jobs[job.Name]
	if old != nil && !replace {
		return ErrDuplicate
	}
	if old == nil && replace {
		return ErrMissing
	}
	item.id = s.cron.Schedule(plan, cron.FuncJob(func() { _ = s.trigger(job.Name, item) }))
	s.jobs[job.Name] = item
	if old != nil {
		s.cron.Remove(old.id)
	}
	return nil
}

func (s *Scheduler) closed() bool { return s.draining || s.ctx != nil && s.ctx.Err() != nil }

// Remove prevents new triggers. An active run remains tracked until it exits.
func (s *Scheduler) Remove(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed() {
		return ErrState
	}
	e := s.jobs[name]
	if e == nil {
		return ErrMissing
	}
	delete(s.jobs, name)
	s.cron.Remove(e.id)
	return nil
}

// List returns an independent snapshot sorted by name.
func (s *Scheduler) List() []Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Snapshot, 0, len(s.jobs))
	for name, e := range s.jobs {
		v := e.stats
		v.Running = s.running[name]
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Trigger attempts one asynchronous execution, without waiting for capacity.
func (s *Scheduler) Trigger(name string) error { return s.trigger(name, nil) }

func (s *Scheduler) trigger(name string, expected *entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx == nil || s.closed() {
		return ErrState
	}
	e := s.jobs[name]
	if e == nil || expected != nil && expected != e {
		return ErrMissing
	}
	if s.total >= s.cfg.MaxConcurrent || e.job.Overlap == Skip && s.running[name] > 0 {
		e.stats.Skipped++
		return ErrBusy
	}
	s.total++
	s.running[name]++
	e.stats.Started++
	s.wg.Go(func() {
		failed := false
		defer func() {
			panicked := recover() != nil
			s.mu.Lock()
			defer s.mu.Unlock()
			s.total--
			s.running[name]--
			if s.running[name] == 0 {
				delete(s.running, name)
			}
			if failed || panicked {
				e.stats.Failed++
			}
			if panicked {
				e.stats.Panics++
			}
		}()
		failed = e.job.Run(s.ctx) != nil
	})
	return nil
}

// Start schedules jobs until the parent context ends or Stop is called.
func (s *Scheduler) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx != nil || s.draining {
		return ErrState
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.ctx, s.cancel = context.WithCancel(ctx)
	s.cron.Start()
	go func() {
		<-s.ctx.Done()
		s.Drain()
		<-s.cron.Stop().Done()
		s.wg.Wait()
		close(s.done)
	}()
	return nil
}

// Drain disallows new admissions and edits without canceling admitted runs.
func (s *Scheduler) Drain() { s.mu.Lock(); s.draining = true; s.mu.Unlock() }

// StopError reports names and counts of unfinished runs at the wait deadline.
type StopError struct {
	Cause   error
	Running map[string]int
}

func (e *StopError) Error() string { return "schedule: unfinished shutdown: " + e.Cause.Error() }
func (e *StopError) Unwrap() error { return e.Cause }

// Stop cancels active jobs and waits until the deadline. After a timeout,
// callers may invoke Stop again to await actual termination.
func (s *Scheduler) Stop(ctx context.Context) error {
	s.mu.Lock()
	s.draining = true
	cancel := s.cancel
	s.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		s.mu.Lock()
		defer s.mu.Unlock()
		running := make(map[string]int, len(s.running))
		for name, n := range s.running {
			running[name] = n
		}
		return &StopError{Cause: ctx.Err(), Running: running}
	}
}
