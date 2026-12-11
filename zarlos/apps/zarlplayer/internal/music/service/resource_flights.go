package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

// ResourceOutcome is the completion-owned projection of a metadata or lyrics read.
// A flight's Snapshot detaches its mutable fields from all other readers.
type ResourceOutcome struct {
	Lyrics  music.LyricsComponent
	Track   music.CachedTrack
	Found   bool
	Catalog music.CatalogPage
}

func (r ResourceOutcome) clone() ResourceOutcome {
	r.Lyrics.Document = copyLyrics(r.Lyrics.Document)
	if r.Lyrics.Problem != nil {
		problem := *r.Lyrics.Problem
		r.Lyrics.Problem = &problem
	}
	r.Track.Track = music.CloneTrack(r.Track.Track)
	r.Catalog = music.CloneCatalogPage(r.Catalog)
	return r
}

type resourceCompletion struct {
	value ResourceOutcome
	refs  int
}

// ResourceFlights owns completion projections and durable retrieval eligibility.
// It takes ownership of manager's shutdown; other users may borrow that manager
// for the same admission budget. The store and identity function outlive Close.
// No result is cached after both its worker and its leases finish.
type ResourceFlights struct {
	ctx        context.Context
	store      *library.Store
	manager    *operations.Manager
	identity   func(string) bool
	mu         sync.Mutex
	closed     bool
	byDone     map[<-chan struct{}]*resourceCompletion
	admissions sync.WaitGroup
	observers  sync.WaitGroup
	closeOnce  sync.Once
}

// NewResourceFlights assembles the shared operation owner and its durable budget
// policy. identity accepts an account while it still owns this service's cache.
func NewResourceFlights(ctx context.Context, store *library.Store, manager *operations.Manager, identity func(string) bool) *ResourceFlights {
	return &ResourceFlights{ctx: ctx, store: store, manager: manager, identity: identity, byDone: make(map[<-chan struct{}]*resourceCompletion)}
}

func (p *ResourceFlights) begin(caller context.Context) error {
	if err := caller.Err(); err != nil {
		return err
	}
	if err := p.ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return operations.ErrClosed
	}
	p.admissions.Add(1)
	return nil
}

// AcquireOperation admits work under the same shared capacity and durable local
// deadline backoff as result-bearing reads. A lease must always be released.
func (p *ResourceFlights) AcquireOperation(ctx context.Context, key string, policy operations.Policy, background bool, run func(context.Context) error) (*operations.Lease, error) {
	if err := p.begin(ctx); err != nil {
		return nil, err
	}
	defer p.admissions.Done()
	return p.acquireOperation(ctx, key, policy, background, run)
}

func (p *ResourceFlights) acquireOperation(ctx context.Context, key string, policy operations.Policy, background bool, run func(context.Context) error) (*operations.Lease, error) {
	retry, found, err := p.store.OperationFailure(ctx, key)
	if err != nil {
		return nil, err
	}
	if found && time.Now().Before(retry) {
		return nil, &RetrievalTimeoutError{RetryAt: retry}
	}
	return p.manager.Acquire(ctx, key, policy, background, func(jobCtx context.Context) error {
		resultErr := run(jobCtx)
		if errors.Is(context.Cause(jobCtx), operations.ErrBudgetExceeded) && (resultErr == nil || errors.Is(resultErr, context.Canceled) || errors.Is(resultErr, context.DeadlineExceeded)) {
			retry := time.Now().Add(retrievalBackoff)
			if p.ctx.Err() != nil || !p.identity(keyAccount(key)) {
				return operations.ErrBudgetExceeded
			}
			persistCtx, cancel := context.WithTimeout(context.WithoutCancel(p.ctx), 2*time.Second)
			defer cancel()
			return errors.Join(&RetrievalTimeoutError{RetryAt: retry}, p.store.PutOperationFailure(persistCtx, key, retry))
		}
		if resultErr == nil && jobCtx.Err() == nil && p.ctx.Err() == nil && p.identity(keyAccount(key)) {
			clearCtx, cancel := context.WithTimeout(context.WithoutCancel(p.ctx), 2*time.Second)
			defer cancel()
			return p.store.ClearOperationFailure(clearCtx, key)
		}
		return resultErr
	})
}

// ResourceFlight is one lease on an immutable completion. Replacement reads for
// the same key cannot change its result. Release is safe to repeat.
type ResourceFlight struct {
	lease      *operations.Lease
	owner      *ResourceFlights
	completion *resourceCompletion
	once       sync.Once
}

// Acquire joins or starts one result-bearing read. Only the first callback for
// an active key executes; joined leases share its completion identity.
func (p *ResourceFlights) Acquire(ctx context.Context, key string, policy operations.Policy, background bool, run func(context.Context) (ResourceOutcome, error)) (*ResourceFlight, error) {
	if err := p.begin(ctx); err != nil {
		return nil, err
	}
	defer p.admissions.Done()
	candidate := &resourceCompletion{}
	p.mu.Lock()
	defer p.mu.Unlock()
	lease, err := p.acquireOperation(ctx, key, policy, background, func(ctx context.Context) error {
		value, err := run(ctx)
		candidate.value = value.clone()
		return err
	})
	if err != nil {
		return nil, err
	}
	done := lease.Done()
	completion := p.byDone[done]
	if completion == nil {
		completion = candidate
		p.byDone[done] = completion
		p.observers.Add(1)
		go func() {
			defer p.observers.Done()
			<-done
			p.mu.Lock()
			if completion.refs == 0 {
				delete(p.byDone, done)
			}
			p.mu.Unlock()
		}()
	}
	completion.refs++
	return &ResourceFlight{lease: lease, owner: p, completion: completion}, nil
}

// Done closes when this completion's worker has stopped.
func (f *ResourceFlight) Done() <-chan struct{} { return f.lease.Done() }

// Err waits for and returns this completion's error.
func (f *ResourceFlight) Err() error { return f.lease.Err() }

// Wait waits for completion or caller cancellation without releasing the lease.
func (f *ResourceFlight) Wait(ctx context.Context) error { return f.lease.Wait(ctx) }

// Retain lets a refresh finish after its last foreground lease is released.
func (f *ResourceFlight) Retain() { f.lease.Retain() }

// Snapshot waits for completion and returns an independent result, including
// partial results when Err is non-nil.
func (f *ResourceFlight) Snapshot() ResourceOutcome {
	<-f.Done()
	return f.completion.value.clone()
}

// Release relinquishes this lease and removes unreferenced completed results.
func (f *ResourceFlight) Release() {
	f.once.Do(func() {
		f.lease.Release()
		p := f.owner
		p.mu.Lock()
		defer p.mu.Unlock()
		f.completion.refs--
		if f.completion.refs == 0 {
			select {
			case <-f.Done():
				delete(p.byDone, f.Done())
			default:
			}
		}
	})
}

// Retained reports the number of completion projections still owned by workers
// or live leases. Completed results are not a resource-key cache.
func (p *ResourceFlights) Retained() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.byDone)
}

// Close rejects new admissions, cancels and joins all shared work, then joins its
// completion observers. It does not close the borrowed durable store.
func (p *ResourceFlights) Close() {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		p.mu.Unlock()
		p.manager.Close()
		p.admissions.Wait()
		p.observers.Wait()
	})
}
