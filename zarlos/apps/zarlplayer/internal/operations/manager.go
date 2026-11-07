// Package operations owns bounded, keyed resource work without caching its results.
package operations

import (
	"context"
	"errors"
	"sync"
	"time"
)

var (
	ErrBudgetExceeded = errors.New("operation budget exceeded")
	ErrQueueFull      = errors.New("operation capacity full")
	ErrClosed         = errors.New("operation manager closed")
)

// Policy applies when a job is first admitted; joiners do not change its deadline.
// A nonpositive Budget means no additional deadline beyond the manager parent.
type Policy struct{ Budget time.Duration }

type Manager struct {
	mu        sync.Mutex
	parent    context.Context
	maxActive int
	active    map[string]*job
	admitted  int // workers admitted but not yet returned, including detached jobs
	changes   chan struct{}
	closed    bool
	wg        sync.WaitGroup
}

type job struct {
	done       chan struct{}
	cancel     context.CancelFunc
	waiters    int
	background bool
	err        error // published before done closes
}

// Lease is one caller's interest in a shared job. Wait does not release the
// lease: callers must Release (typically deferred), even after Wait returns.
type Lease struct {
	manager  *Manager
	job      *job
	stopMu   sync.Mutex
	stop     func() bool
	released bool
	once     sync.Once
}

// New creates an owner with a shared, non-queuing limit across all keys.
// maxActive <= 0 refuses new jobs (but still permits joining existing ones).
func New(parent context.Context, maxActive int) *Manager {
	if parent == nil {
		panic("operations: nil parent context")
	}
	return &Manager{parent: parent, maxActive: maxActive, active: make(map[string]*job), changes: make(chan struct{})}
}

// Acquire joins an active key or admits one job. A full owner rejects new keys
// immediately with ErrQueueFull. Only the first caller's run and policy are used.
// A background job survives the last foreground release; Retain can opt in later.
func (m *Manager) Acquire(caller context.Context, key string, policy Policy, background bool, run func(context.Context) error) (*Lease, error) {
	if caller == nil || key == "" || run == nil {
		return nil, errors.New("operations: caller, key and run are required")
	}
	if err := caller.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrClosed
	}
	if err := m.parent.Err(); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	if err := caller.Err(); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	j := m.active[key]
	if j == nil {
		if m.admitted >= m.maxActive {
			m.mu.Unlock()
			return nil, ErrQueueFull
		}
		var ctx context.Context
		var cancel context.CancelFunc
		if policy.Budget > 0 {
			ctx, cancel = context.WithTimeoutCause(m.parent, policy.Budget, ErrBudgetExceeded)
		} else {
			ctx, cancel = context.WithCancel(m.parent)
		}
		j = &job{done: make(chan struct{}), cancel: cancel}
		m.active[key] = j
		m.admitted++
		m.wg.Add(1)
		go m.run(key, j, ctx, run)
	}
	j.waiters++
	j.background = j.background || background
	l := &Lease{manager: m, job: j}
	m.mu.Unlock()

	stop := context.AfterFunc(caller, l.Release)
	l.stopMu.Lock()
	l.stop = stop
	if l.released {
		stop()
	}
	l.stopMu.Unlock()
	return l, nil
}

func (m *Manager) run(key string, j *job, ctx context.Context, run func(context.Context) error) {
	defer m.wg.Done()
	err := run(ctx)
	cause := context.Cause(ctx)
	// Preserve a provider's concrete failure (for example HTTP 429) even if
	// the budget expired before the provider returned it.
	if errors.Is(cause, ErrBudgetExceeded) && (err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		err = ErrBudgetExceeded
	} else if cause != nil && (err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		err = cause
	}
	m.mu.Lock()
	m.admitted--
	j.err = err
	if m.active[key] == j {
		delete(m.active, key)
	}
	close(j.done)
	if !m.closed {
		close(m.changes)
		m.changes = make(chan struct{})
	}
	m.mu.Unlock()
	j.cancel()
}

func (l *Lease) Done() <-chan struct{} { return l.job.done }

// Err is meaningful after Done closes.
func (l *Lease) Err() error {
	<-l.job.done
	return l.job.err
}

// Wait waits for completion or ctx cancellation; it does not Release.
func (l *Lease) Wait(ctx context.Context) error {
	select {
	case <-l.job.done:
		return l.job.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Release relinquishes this caller's interest. A detached, canceled job still
// belongs to the manager until its worker exits, and Close joins it.
func (l *Lease) Release() {
	l.once.Do(func() {
		l.stopMu.Lock()
		l.released = true
		if l.stop != nil {
			l.stop()
		}
		l.stopMu.Unlock()
		m := l.manager
		m.mu.Lock()
		j := l.job
		j.waiters--
		if j.waiters == 0 && !j.background && m.activeKeyJob(j) {
			j.cancel()
		}
		m.mu.Unlock()
	})
}

// activeKeyJob removes a canceled job by identity, never a replacement.
// Called with m.mu held.
func (m *Manager) activeKeyJob(j *job) bool {
	for key, active := range m.active {
		if active == j {
			delete(m.active, key)
			return true
		}
	}
	return false
}

// Retain explicitly keeps a job alive after all foreground leases leave.
func (l *Lease) Retain() {
	m := l.manager
	m.mu.Lock()
	l.stopMu.Lock()
	if !l.released {
		l.job.background = true
	}
	l.stopMu.Unlock()
	m.mu.Unlock()
}

// Cancel revokes an active key; its worker retains capacity until it exits.
func (m *Manager) Cancel(key string) {
	m.mu.Lock()
	if j := m.active[key]; j != nil {
		delete(m.active, key)
		j.cancel()
	}
	m.mu.Unlock()
}

// CancelMatching revokes matching keys without retaining a second owner registry.
func (m *Manager) CancelMatching(match func(string) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, j := range m.active {
		if match(key) {
			delete(m.active, key)
			j.cancel()
		}
	}
}

// Updated returns the current job's completion signal, or an already-closed
// channel if no job is active for key.
func (m *Manager) Updated(key string) <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j := m.active[key]; j != nil {
		return j.done
	}
	return closedSignal
}

var closedSignal = func() <-chan struct{} { ch := make(chan struct{}); close(ch); return ch }()

// Changes is a snapshot signal for the next job completion, not a result cache.
func (m *Manager) Changes() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.changes
}

// Active counts admitted workers, including canceled workers no longer keyed.
func (m *Manager) Active() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.admitted
}

// Waiters reports the current number of interests for a key.
func (m *Manager) Waiters(key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j := m.active[key]; j != nil {
		return j.waiters
	}
	return 0
}

// Close prevents admission, cancels all workers and waits for their exit.
// Workers must honor their contexts for Close to finish.
func (m *Manager) Close() {
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		for _, j := range m.active {
			j.cancel()
		}
		close(m.changes)
	}
	m.mu.Unlock()
	m.wg.Wait()
}
