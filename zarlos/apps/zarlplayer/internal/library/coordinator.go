package library

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

// VersionProvider can validate a snapshot without downloading all item metadata.
type VersionProvider interface {
	CheckVersion(context.Context, string) (string, error)
}

type Provider interface {
	Resolve(context.Context, string) (music.Playlist, error)
}

const refreshTimeout = 30 * time.Second
const retryDelay = time.Minute

// BudgetError identifies an exhausted local operation budget and its next eligibility.
type BudgetError struct{ RetryAt time.Time }

func (e *BudgetError) Error() string            { return "library: operation budget exceeded (retry later)" }
func (e *BudgetError) Unwrap() error            { return operations.ErrBudgetExceeded }
func (e *BudgetError) RetryDeadline() time.Time { return e.RetryAt }

// Coordinator owns snapshot policy; operations.Manager owns refresh execution.
type Coordinator struct {
	store      *Store
	provider   Provider
	account    string
	ctx        context.Context
	cancel     context.CancelFunc
	manager    *operations.Manager
	ownManager bool
	mu         sync.Mutex
	closed     bool
	closeDone  chan struct{}
	active     map[<-chan struct{}]string // completion signals retained only until the next admission/Close
	retry      map[string]time.Time
	failures   map[string]error
	now        func() time.Time
	budget     time.Duration
}

// NewCoordinator owns a private operation manager for snapshot refreshes.
func NewCoordinator(store *Store, provider Provider, account string) *Coordinator {
	manager := operations.New(context.Background(), 64)
	c := NewCoordinatorWithManager(context.Background(), manager, store, provider, account)
	c.ownManager = true
	return c
}

// NewCoordinatorWithManager borrows the manager and binds work to parent.
func NewCoordinatorWithManager(parent context.Context, manager *operations.Manager, store *Store, provider Provider, account string) *Coordinator {
	ctx, cancel := context.WithCancel(parent)
	return &Coordinator{store: store, provider: provider, account: account, ctx: ctx, cancel: cancel, manager: manager, closeDone: make(chan struct{}), active: make(map[<-chan struct{}]string), retry: make(map[string]time.Time), failures: make(map[string]error), now: time.Now, budget: refreshTimeout}
}

func (c *Coordinator) key(id string) string { return c.account + "|context|" + id }

// Updated observes the current refresh, including completion after its store write.
func (c *Coordinator) Updated(id string) <-chan struct{} {
	return c.manager.Updated(c.key(id))
}

// Failure returns the retry deadline and the last refresh failure for id.
func (c *Coordinator) Failure(id string) (time.Time, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.retry[id], c.failures[id]
}

func (c *Coordinator) Open(ctx context.Context, id string, force bool) (music.Playlist, error) {
	if err := ctx.Err(); err != nil {
		return music.Playlist{}, err
	}
	cached, err := c.store.Get(ctx, c.account, id)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return music.Playlist{}, err
	}
	hasCache := err == nil
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return music.Playlist{}, errors.New("library: coordinator closed")
	}
	now := c.now()
	if hasCache && !force && now.Before(cached.NextCheck) {
		c.mu.Unlock()
		cached.Status = "cached"
		return cached, nil
	}
	key := c.key(id)
	// Eligibility is durable across coordinator and service lifetimes, including Force.
	deadline, exists, readErr := c.store.OperationFailure(ctx, key)
	if readErr != nil {
		c.mu.Unlock()
		return music.Playlist{}, readErr
	}
	if exists && now.Before(deadline) {
		c.retry[id] = deadline
		c.failures[id] = &BudgetError{RetryAt: deadline}
	}
	if now.Before(c.retry[id]) {
		failure := c.failures[id]
		c.mu.Unlock()
		if hasCache {
			cached.Status = "refresh error (retry later)"
			if failure != nil {
				cached.RefreshError = failure.Error()
			}
			return cached, nil
		}
		return music.Playlist{}, failure
	}
	// Prune completed signals; the registry only exists to join our own work on Close.
	for done := range c.active {
		select {
		case <-done:
			delete(c.active, done)
		default:
		}
	}
	background := hasCache && !force
	jobCached := cached // the caller may annotate its own snapshot while the worker runs
	lease, acquireErr := c.manager.Acquire(ctx, key, operations.Policy{Budget: c.budget}, background, func(jobCtx context.Context) error {
		stop := context.AfterFunc(c.ctx, func() { c.manager.Cancel(key) })
		defer stop()
		return c.run(jobCtx, id, jobCached, hasCache)
	})
	if acquireErr == nil {
		c.active[lease.Done()] = key
	}
	c.mu.Unlock()
	if acquireErr != nil {
		if hasCache {
			cached.Status = "refresh error"
			cached.RefreshError = acquireErr.Error()
			return cached, nil
		}
		return music.Playlist{}, acquireErr
	}
	defer lease.Release()
	if background {
		cached.Status = "refreshing"
		return cached, nil
	}
	if err := lease.Wait(ctx); err != nil {
		if ctx.Err() != nil {
			return music.Playlist{}, ctx.Err()
		}
		if hasCache {
			cached.Status = "refresh error"
			cached.RefreshError = err.Error()
			return cached, nil
		}
		return music.Playlist{}, err
	}
	p, err := c.store.Get(ctx, c.account, id)
	if err == nil {
		p.Status = "updated"
	}
	return p, err
}

// run validates and commits one snapshot. Its error is published by Manager after it exits.
func (c *Coordinator) run(ctx context.Context, id string, cached music.Playlist, hasCache bool) error {
	var p music.Playlist
	var err error
	unchanged := false
	if versions, ok := c.provider.(VersionProvider); ok && hasCache && cached.Version != "" {
		var version string
		version, err = versions.CheckVersion(ctx, id)
		unchanged = err == nil && version != "" && version == cached.Version
	}
	if err == nil {
		if unchanged {
			err = c.store.Touch(ctx, c.account, id, c.now().UTC())
			if err == nil {
				_, err = c.store.Get(ctx, c.account, id)
			}
		} else {
			p, err = c.provider.Resolve(ctx, id)
			if errors.Is(err, music.ErrPlaylistChanged) {
				timer := time.NewTimer(100 * time.Millisecond)
				select {
				case <-ctx.Done():
					err = ctx.Err()
				case <-timer.C:
					if err = ctx.Err(); err == nil {
						p, err = c.provider.Resolve(ctx, id)
					}
				}
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
			}
		}
	}
	if err == nil && !unchanged {
		if p.ID != id {
			err = errors.New("library: provider returned mismatched playlist ID")
		} else if err = ctx.Err(); err == nil {
			p.FetchedAt = c.now().UTC()
			p.NextCheck = time.Time{}
			err = c.store.Put(ctx, c.account, p)
			if err == nil {
				_, err = c.store.Get(ctx, c.account, id)
			}
		}
	}
	if errors.Is(context.Cause(ctx), operations.ErrBudgetExceeded) && (err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		err = operations.ErrBudgetExceeded
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(c.ctx), 2*time.Second)
		clearErr := c.store.ClearOperationFailure(writeCtx, c.key(id))
		cancel()
		if clearErr != nil {
			return clearErr
		}
		delete(c.retry, id)
		delete(c.failures, id)
	} else if ctx.Err() == nil || errors.Is(context.Cause(ctx), operations.ErrBudgetExceeded) {
		if len(c.retry) >= 512 {
			for k, until := range c.retry {
				if !c.now().Before(until) {
					delete(c.retry, k)
					delete(c.failures, k)
				}
			}
			if len(c.retry) >= 512 {
				for k := range c.retry {
					delete(c.retry, k)
					delete(c.failures, k)
					break
				}
			}
		}
		deadline := c.now().Add(retryDelay)
		if errors.Is(err, operations.ErrBudgetExceeded) && errors.Is(context.Cause(ctx), operations.ErrBudgetExceeded) {
			writeCtx, cancel := context.WithTimeout(context.WithoutCancel(c.ctx), 2*time.Second)
			persistErr := c.store.PutOperationFailure(writeCtx, c.key(id), deadline)
			cancel()
			if persistErr != nil {
				return errors.Join(err, persistErr)
			}
			err = &BudgetError{RetryAt: deadline}
		}
		c.retry[id] = deadline
		c.failures[id] = err
	}
	return err
}

func (c *Coordinator) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		<-c.closeDone
		return nil
	}
	c.closed = true
	c.cancel()
	pending := make(map[<-chan struct{}]string, len(c.active))
	for done, key := range c.active {
		pending[done] = key
	}
	c.active = make(map[<-chan struct{}]string)
	c.mu.Unlock()
	for _, key := range pending {
		c.manager.Cancel(key)
	}
	for done := range pending {
		<-done
	}
	if c.ownManager {
		c.manager.Close()
	}
	close(c.closeDone)
	return nil
}
