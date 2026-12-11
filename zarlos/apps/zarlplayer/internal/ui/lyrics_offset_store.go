package ui

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type lyricsOffsetWrite struct {
	id     lyricsDelayKey
	offset int64
	serial uint64
}

type lyricsOffsetResult struct {
	lyricsOffsetWrite
	err error
}

// A single UI-owned writer coalesces rapid presses without losing another key's
// latest value. Neither a key event nor a Tea command performs persistence IO.
type lyricsOffsetStore struct {
	ctx       context.Context
	cancel    context.CancelFunc
	service   music.Service
	wake      chan struct{}
	stop      chan struct{}
	done      chan struct{}
	results   chan lyricsOffsetResult
	mu        sync.Mutex
	closeOnce sync.Once
	pending   map[lyricsDelayKey]lyricsOffsetWrite
	order     []lyricsDelayKey
}

func newLyricsOffsetStore(parent context.Context, service music.Service) *lyricsOffsetStore {
	if _, ok := service.(music.LyricsOffsetSetter); !ok {
		return nil
	}
	ctx, cancel := context.WithCancel(parent)
	w := &lyricsOffsetStore{ctx: ctx, cancel: cancel, service: service, wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}), results: make(chan lyricsOffsetResult, 64), pending: make(map[lyricsDelayKey]lyricsOffsetWrite)}
	go w.run()
	return w
}

func (w *lyricsOffsetStore) submit(v lyricsOffsetWrite) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, exists := w.pending[v.id]; !exists {
		if len(w.pending) >= 64 {
			return false
		}
		w.order = append(w.order, v.id)
	}
	w.pending[v.id] = v
	select {
	case w.wake <- struct{}{}:
	default:
	}
	return true
}

func (w *lyricsOffsetStore) take() (lyricsOffsetWrite, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.order) == 0 {
		return lyricsOffsetWrite{}, false
	}
	id := w.order[0]
	w.order = w.order[1:]
	v := w.pending[id]
	delete(w.pending, id)
	return v, true
}

// Account-scoped command is preferred. For legacy setters a snapshot check
// prevents already-switched identities from being written to the new account.
func (w *lyricsOffsetStore) persist(ctx context.Context, v lyricsOffsetWrite) error {
	if scoped, ok := w.service.(interface {
		SetLyricsOffsetForAccount(context.Context, string, string, string, int64) error
	}); ok {
		return scoped.SetLyricsOffsetForAccount(ctx, v.id.account, v.id.uri, v.id.source, v.offset)
	}
	if w.service.Snapshot().Account != v.id.account {
		return errors.New("lyrics account changed")
	}
	setter, ok := w.service.(music.LyricsOffsetSetter)
	if !ok {
		return music.ErrUnsupported
	}
	return setter.SetLyricsOffset(ctx, v.id.uri, v.id.source, v.offset)
}

func (w *lyricsOffsetStore) report(v lyricsOffsetWrite, err error) {
	select {
	case w.results <- lyricsOffsetResult{v, err}:
	default:
		// UI may be exiting. Keep this queue bounded, retaining the latest event.
		select {
		case <-w.results:
		default:
		}
		select {
		case w.results <- lyricsOffsetResult{v, err}:
		default:
		}
	}
}

func (w *lyricsOffsetStore) run() {
	defer close(w.done)
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-w.stop:
			return
		case <-w.wake:
			// Quiet interval collapses repeated key presses to one command per key.
			timer := time.NewTimer(150 * time.Millisecond)
		debounce:
			for {
				select {
				case <-w.wake:
					if !timer.Stop() {
						select {
						case <-timer.C:
						default:
						}
					}
					timer.Reset(150 * time.Millisecond)
				case <-timer.C:
					break debounce
				case <-w.stop:
					timer.Stop()
					return
				case <-w.ctx.Done():
					timer.Stop()
					return
				}
			}
			for {
				v, ok := w.take()
				if !ok {
					break
				}
				err := w.persist(w.ctx, v)
				if w.ctx.Err() != nil {
					w.mu.Lock()
					if _, newer := w.pending[v.id]; !newer {
						w.pending[v.id] = v
						w.order = append(w.order, v.id)
					}
					w.mu.Unlock()
					return
				}
				w.report(v, err)
			}
		}
	}
}

func (w *lyricsOffsetStore) Close() {
	if w == nil {
		return
	}
	w.closeOnce.Do(func() { close(w.stop); w.cancel() })
	<-w.done
	// If the parent context ended before Close selected stop, the worker may
	// have exited with queued values. Use the same bounded local flush here.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(w.ctx), 2*time.Second)
	defer cancel()
	for {
		v, ok := w.take()
		if !ok || ctx.Err() != nil {
			return
		}
		w.report(v, w.persist(ctx, v))
	}
}

func (m *model) pollLyricsOffsetWrites() {
	w := m.lyricsOffsetWriter
	if w == nil {
		return
	}
	for {
		select {
		case r := <-w.results:
			if m.lyrics.pending[r.id] != r.serial {
				continue
			}
			delete(m.lyrics.pending, r.id)
			if r.err != nil && m.playback.Account == r.id.account && m.playback.Track.URI == r.id.uri && m.lyrics.document.Source == r.id.source {
				m.lyrics.flash("could not save lyrics timing", m)
			}
		default:
			return
		}
	}
}
