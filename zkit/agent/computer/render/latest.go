package render

import (
	"context"
	"errors"
	"sync"
)

var (
	// ErrSourceChanged prevents a late result from a different connection
	// replacing the active stream. Start a new Latest on reconnect.
	ErrSourceChanged = errors.New("capture source changed")
	// ErrOutOfOrder reports duplicate or regressing source sequences.
	ErrOutOfOrder = errors.New("capture sequence did not advance")
)

// Latest retains one read-only observation per typed stream, not one per
// consumer. Use separate slots for different sources, crops and projections.
// The zero value is empty. Do not copy after use.
type Latest[T Payload] struct {
	mu      sync.Mutex
	current Rendered[T]
	changed chan struct{}
}

// Publish replaces the previous observation without waiting for consumers.
// Sequences start at one. Publishing never invalidates a reader's old buffer.
func (l *Latest[T]) Publish(next Rendered[T]) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.current.Sequence != 0 && l.current.Source != next.Source {
		return ErrSourceChanged
	}
	if next.Sequence <= l.current.Sequence {
		return ErrOutOfOrder
	}
	l.current = next
	if l.changed != nil {
		close(l.changed)
		l.changed = nil
	}
	return nil
}

// Load returns the most recent observation and whether one has been published.
func (l *Latest[T]) Load() (Rendered[T], bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.current, l.current.Sequence != 0
}

// Wait returns the newest observation after the supplied source sequence.
// Pass zero for the first observation. The stream owner cancels ctx on shutdown.
func (l *Latest[T]) Wait(ctx context.Context, after uint64) (Rendered[T], error) {
	for ctx.Err() == nil {
		l.mu.Lock()
		if l.current.Sequence > after {
			result := l.current
			l.mu.Unlock()
			return result, nil
		}
		if l.changed == nil {
			l.changed = make(chan struct{})
		}
		changed := l.changed
		l.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-changed:
		}
	}
	return Rendered[T]{}, ctx.Err()
}
