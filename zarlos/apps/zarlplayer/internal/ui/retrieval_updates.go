package ui

import (
	"context"
	"sync"

	tea "charm.land/bubbletea/v2"
)

// refreshIntent identifies the browser resource whose Updated channel completed.
type refreshIntent struct {
	kind, id string
	gen      uint64
	channel  <-chan struct{}
}

type retrievalUpdates struct {
	ctx      context.Context
	requests chan refreshIntent
	ready    chan refreshIntent
	done     chan struct{}
	once     sync.Once
}

// Exactly one Run-owned waiter; replacing a subscription abandons the old wait.
func newRetrievalUpdates(ctx context.Context) *retrievalUpdates {
	w := &retrievalUpdates{ctx: ctx, requests: make(chan refreshIntent, 1), ready: make(chan refreshIntent, 1), done: make(chan struct{})}
	go func() {
		defer close(w.done)
		var current refreshIntent
		for {
			select {
			case <-ctx.Done():
				return
			case next := <-w.requests:
				current = next
			case <-current.channel:
				// A closed channel is observed only once, even if Get returns it again.
				select {
				case w.ready <- current:
				default:
					select {
					case <-w.ready:
					default:
					}
					select {
					case w.ready <- current:
					default:
					}
				}
				current.channel = nil
			}
		}
	}()
	return w
}

func (w *retrievalUpdates) replace(r refreshIntent) {
	if w == nil {
		return
	}
	select {
	case w.requests <- r:
	default:
		select {
		case <-w.requests:
		default:
		}
		select {
		case w.requests <- r:
		default:
		}
	}
}

func (w *retrievalUpdates) Close() {
	if w == nil {
		return
	}
	w.once.Do(func() { <-w.done }) // Run cancels the parent context first.
}

func (m *model) visibleRetrieval(r refreshIntent) bool {
	if r.gen != m.viewGen {
		return false
	}
	switch r.kind {
	case "library":
		return m.page == libraryPageName
	case pollRequestKind:
		return m.page == tracksPageName && m.playlistID == r.id
	}
	return false
}

func (m *model) watchRetrieval(r refreshIntent, updated <-chan struct{}) {
	if !m.visibleRetrieval(r) {
		return
	}
	if m.watch.kind == r.kind && m.watch.id == r.id && m.watch.gen == r.gen && m.watch.channel == updated {
		return
	}
	r.channel = updated
	m.watch = r
	m.updates.replace(r)
}

func (m *model) syncRetrievalView() {
	if m.watch.kind != "" && !m.visibleRetrieval(m.watch) {
		m.watch = refreshIntent{}
		m.updates.replace(refreshIntent{})
	}
}

func (m *model) drainRetrievalUpdate() tea.Cmd {
	if m.updates == nil {
		return nil
	}
	select {
	case r := <-m.updates.ready:
		if !m.visibleRetrieval(r) || m.watch != r {
			return nil
		}
		if r.kind == "library" {
			return m.libraryCommand("librarypoll", r.gen)
		}
		return m.open(r.id, false, pollRequestKind, r.gen)
	default:
		return nil
	}
}
