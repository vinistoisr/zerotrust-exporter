// Package collect runs the collectors in the background and serves their latest
// results to Prometheus.
package collect

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/cloudflare"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/metrics"
)

// Task collects one kind of data from one place. Tasks are independent, so a
// missing permission or an outage affects only the metrics it should.
type Task struct {
	Name       string
	Group      string // the on/off setting that controls it
	Permission string // token permission it needs, as named in the dashboard
	Interval   time.Duration
	Run        func(ctx context.Context) (*metrics.Batch, error)
}

// State is the outcome of a task's latest run.
type State struct {
	Name, Group, Permission string

	Ran         bool
	Err         error
	Denied      bool // the token lacks permission
	Unavailable bool // the account's plan does not include this
	LastRun     time.Time
	LastSuccess time.Time
	Duration    time.Duration
	Series      int

	batch *metrics.Batch
	delay time.Duration
}

const (
	runTimeout   = 2 * time.Minute
	deniedRetry  = 15 * time.Minute
	minStaleness = 5 * time.Minute
	// Cloudflare allows 1,200 calls per five minutes. A task that needs many
	// calls, such as listing a large fleet, runs less often to stay well below.
	delayPerCall = 1500 * time.Millisecond
)

// Skipped reports whether the data cannot be read, as opposed to a failure.
func (s State) Skipped() bool { return s.Denied || s.Unavailable }

// Scheduler runs one account's tasks and implements prometheus.Collector.
type Scheduler struct {
	Account string // name to show when there is more than one

	tasks  []Task
	mu     sync.RWMutex
	states map[string]*State
}

// NewScheduler creates a scheduler for the given tasks.
func NewScheduler(account string, tasks []Task) *Scheduler {
	s := &Scheduler{Account: account, tasks: tasks, states: map[string]*State{}}
	for _, t := range tasks {
		s.states[t.Name] = &State{Name: t.Name, Group: t.Group, Permission: t.Permission}
	}
	return s
}

// Start runs every task until ctx is cancelled.
func (s *Scheduler) Start(ctx context.Context) {
	for i, t := range s.tasks {
		go func() {
			// Spread the first runs out to avoid a burst at startup.
			wait := time.Duration(i) * 200 * time.Millisecond
			for {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
				s.runTask(ctx, t)
				s.mu.RLock()
				wait = s.states[t.Name].delay
				s.mu.RUnlock()
			}
		}()
	}
}

// RunOnce runs every task once and waits for them all.
func (s *Scheduler) RunOnce(ctx context.Context) []State {
	var wg sync.WaitGroup
	for _, t := range s.tasks {
		wg.Go(func() { s.runTask(ctx, t) })
	}
	wg.Wait()
	return s.States()
}

func (s *Scheduler) runTask(ctx context.Context, t Task) {
	runCtx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	runCtx, calls := cloudflare.CountCalls(runCtx)

	start := time.Now()
	batch, err := safeRun(runCtx, t)
	elapsed := time.Since(start)
	if ctx.Err() != nil {
		return // shutting down
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.states[t.Name]
	log := slog.With("account", s.Account, "collector", t.Name)
	wasErr, wasSkipped := st.Err != nil, st.Skipped()
	st.Ran, st.Err = true, err
	st.Denied, st.Unavailable = cloudflare.IsDenied(err), cloudflare.IsUnavailable(err)
	st.LastRun, st.Duration = start, elapsed
	st.delay = max(t.Interval, time.Duration(calls.Load())*delayPerCall)

	switch {
	case err == nil:
		st.batch, st.Series, st.LastSuccess = batch, batch.Len(), time.Now()
		if wasErr {
			log.Info("collector recovered")
		}
		log.Debug("collector finished", "series", st.Series, "duration", elapsed, "next", st.delay)
	case st.Skipped():
		st.delay = max(st.delay, deniedRetry)
		switch {
		case wasSkipped:
		case st.Unavailable:
			log.Info("collector skipped: this account's plan does not include it")
		default:
			log.Warn("collector skipped: the API token lacks permission", "needs", t.Permission, "error", err)
		}
	default:
		log.Error("collector failed", "error", err)
	}
}

// safeRun turns a panic in one collector into an error, so it can never take the
// exporter down.
func safeRun(ctx context.Context, t Task) (b *metrics.Batch, err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("collector panicked", "collector", t.Name, "panic", r, "stack", string(debug.Stack()))
			b, err = nil, fmt.Errorf("internal error: %v", r)
		}
	}()
	b, err = t.Run(ctx)
	if err == nil && b == nil {
		err = errors.New("collector returned nothing")
	}
	return b, err
}

// States returns a copy of every task's state, sorted by name.
func (s *Scheduler) States() []State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]State, 0, len(s.states))
	for _, st := range s.states {
		out = append(out, *st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Ready reports whether every task has run at least once.
func (s *Scheduler) Ready() bool {
	for _, st := range s.States() {
		if !st.Ran {
			return false
		}
	}
	return true
}

// Describe sends nothing, which makes this an unchecked collector: the set of
// series changes as Cloudflare's data does.
func (s *Scheduler) Describe(chan<- *prometheus.Desc) {}

// Collect emits the latest results. It never calls Cloudflare.
func (s *Scheduler) Collect(ch chan<- prometheus.Metric) {
	b := metrics.NewBatch()
	for _, st := range s.States() {
		if !st.Ran {
			continue
		}
		b.Set(metrics.CollectorUp, metrics.Bool(st.Err == nil), st.Name)
		b.Set(metrics.CollectorDenied, metrics.Bool(st.Skipped()), st.Name)
		b.Set(metrics.CollectorDuration, st.Duration.Seconds(), st.Name)
		if !st.LastSuccess.IsZero() {
			b.Set(metrics.CollectorSuccess, float64(st.LastSuccess.Unix()), st.Name)
		}
		// Ride out short failures, then drop the data instead of
		// presenting old values as current.
		if st.batch != nil && time.Since(st.LastSuccess) < max(3*st.delay, minStaleness) {
			st.batch.Emit(ch)
		}
	}
	b.Emit(ch)
}

// exporter reports on the exporter itself.
type exporter struct {
	client  *cloudflare.Client
	version string
}

func (e exporter) Describe(chan<- *prometheus.Desc) {}

func (e exporter) Collect(ch chan<- prometheus.Metric) {
	calls, errs, limited := e.client.Stats()
	b := metrics.NewBatch()
	b.Set(metrics.ExporterUp, 1)
	b.Set(metrics.BuildInfo, 1, e.version, runtime.Version())
	b.Set(metrics.APICalls, float64(calls))
	b.Set(metrics.APIErrors, float64(errs))
	b.Set(metrics.APIRateLimited, float64(limited))
	b.Emit(ch)
}

// Register adds every account's metrics to reg. With more than one account, each
// series gets an account label.
func Register(reg prometheus.Registerer, c *cloudflare.Client, version string, accounts []*Scheduler) {
	reg.MustRegister(exporter{c, version})
	for _, s := range accounts {
		r := reg
		if len(accounts) > 1 {
			r = prometheus.WrapRegistererWith(prometheus.Labels{"account": s.Account}, reg)
		}
		r.MustRegister(s)
	}
}
