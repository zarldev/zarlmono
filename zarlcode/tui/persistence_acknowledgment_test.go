package tui_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlcode/tui"
)

func TestPersistenceAcknowledgmentWaitsForPublicationCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ui := tui.New()
		firstStarted, firstRelease := make(chan struct{}), make(chan struct{})
		secondStarted, secondRelease := make(chan struct{}), make(chan struct{})
		firstFinish := sync.OnceFunc(func() { close(firstRelease) })
		secondFinish := sync.OnceFunc(func() { close(secondRelease) })
		var wg sync.WaitGroup
		defer func() { firstFinish(); secondFinish(); wg.Wait() }()
		// The marker has reached the UI, but its publisher still owns resources.
		published := make(chan tea.Msg, 1)
		command := ui.StartBlockingTranscriptPersist(firstStarted, firstRelease, nil, published)
		wg.Go(func() { command() })
		<-firstStarted
		marker := <-published
		_, acknowledgment := ui.Update(marker)
		if acknowledgment == nil {
			t.Fatal("early marker did not defer acknowledgment")
		}
		delivered := make(chan tea.Msg, 1)
		wg.Go(func() { delivered <- acknowledgment() })
		synctest.Wait()
		select {
		case <-delivered:
			t.Fatal("acknowledgment overtook dependency use")
		default:
		}
		cancelled, cancel := context.WithCancel(t.Context())
		cancel()
		if err := ui.FlushSessionPersistence(cancelled); !errors.Is(err, context.Canceled) {
			t.Errorf("early marker released current ownership: %v", err)
		}
		firstFinish()
		wg.Wait()
		completed := <-delivered
		if _, next := ui.Update(completed); next != nil {
			t.Fatal("unexpected queued operation after acknowledgment")
		}
		// A duplicate deferred marker must not release a subsequent operation.
		next := ui.StartBlockingTranscriptPersist(secondStarted, secondRelease, nil)
		wg.Go(func() { next() })
		<-secondStarted
		if _, duplicate := ui.Update(completed); duplicate != nil {
			t.Error("duplicate acknowledgment affected subsequent work")
		}
		if err := ui.FlushSessionPersistence(cancelled); !errors.Is(err, context.Canceled) {
			t.Errorf("old acknowledgment released newer operation: %v", err)
		}
		secondFinish()
		wg.Wait()
		if err := ui.FlushSessionPersistence(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestShutdownJoinsPublisherAfterEarlyPersistenceAcknowledgment(t *testing.T) {
	writeErr := errors.New("publication error")
	for _, test := range []struct {
		name   string
		err    error
		cancel bool
	}{
		{name: "success"},
		{name: "failure", err: writeErr},
		{name: "application cancellation", cancel: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ui := tui.New()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				ui.SetApplicationContext(ctx)
				started, release := make(chan struct{}), make(chan struct{})
				finish := sync.OnceFunc(func() { close(release) })
				var wg sync.WaitGroup
				defer func() { finish(); wg.Wait() }()
				published := make(chan tea.Msg, 1)
				command := ui.StartBlockingTranscriptPersist(started, release, test.err, published)
				wg.Go(func() { command() })
				<-started
				_, acknowledgment := ui.Update(<-published)
				if acknowledgment == nil {
					t.Fatal("early marker did not defer acknowledgment")
				}
				if test.cancel {
					cancel()
					if msg := acknowledgment(); msg != nil {
						t.Fatalf("canceled acknowledgment returned %T", msg)
					}
				}
				flushed := make(chan error, 1)
				wg.Go(func() { flushed <- ui.FlushSessionPersistence(t.Context()) })
				synctest.Wait()
				select {
				case err := <-flushed:
					t.Fatalf("shutdown overtook publisher: %v", err)
				default:
				}
				finish()
				wg.Wait()
				if err := <-flushed; !errors.Is(err, test.err) {
					t.Errorf("shutdown error = %v, want %v", err, test.err)
				}
				// A late deferred command is harmless after shutdown consumed done.
				if !test.cancel {
					if _, next := ui.Update(acknowledgment()); next != nil {
						t.Fatal("late acknowledgment started work after shutdown")
					}
				}
			})
		})
	}
}
