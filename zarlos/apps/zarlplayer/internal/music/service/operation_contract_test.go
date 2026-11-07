package service_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

func newOperationFlights(t *testing.T) (*service.ResourceFlights, *library.Store, *operations.Manager) {
	t.Helper()
	store, err := library.Open(filepath.Join(t.TempDir(), "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	manager := operations.New(t.Context(), 64)
	flights := service.NewResourceFlights(t.Context(), store, manager, func(account string) bool { return account == "a" })
	t.Cleanup(func() {
		flights.Close()
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return flights, store, manager
}

// All resource kinds share one admission budget, not one registry per kind.
func TestResourceOperationSharedCapacityAndCancellation(t *testing.T) {
	flights, _, manager := newOperationFlights(t)
	started := make(chan struct{}, 64)
	leases := make([]*operations.Lease, 0, 64)
	for i := range 64 {
		lease, err := flights.AcquireOperation(t.Context(), fmt.Sprintf("a|resource|%d", i), operations.Policy{}, false, func(ctx context.Context) error {
			started <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		})
		if err != nil {
			t.Fatal(err)
		}
		leases = append(leases, lease)
	}
	for range leases {
		<-started
	}
	if _, err := flights.AcquireOperation(t.Context(), "a|lyrics|new", operations.Policy{}, false, func(context.Context) error { t.Error("started beyond cap"); return nil }); !errors.Is(err, operations.ErrQueueFull) {
		t.Fatalf("expected shared capacity error, got %v", err)
	}
	for _, lease := range leases {
		lease.Release()
	}
	deadline := time.Now().Add(time.Second)
	for manager.Active() != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if manager.Active() != 0 {
		t.Fatal("released operations remain active")
	}
}

func TestResourceOperationCloseJoinsWorkers(t *testing.T) {
	flights, _, _ := newOperationFlights(t)
	stopped := make(chan struct{})
	lease, err := flights.AcquireOperation(t.Context(), "a|track|close", operations.Policy{}, true, func(ctx context.Context) error {
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	lease.Release()
	flights.Close()
	select {
	case <-stopped:
	default:
		t.Fatal("Close returned before resource worker stopped")
	}
}

// The public service must join resource workers before returning from Close.
type closeWaitLyricsEngine struct {
	*fixtureEngine
	started chan struct{}
	stopped chan struct{}
}

func (e *closeWaitLyricsEngine) Lyrics(ctx context.Context, _ string) (music.Lyrics, error) {
	close(e.started)
	<-ctx.Done()
	close(e.stopped)
	return music.Lyrics{}, ctx.Err()
}

func TestResourceServiceCloseJoinsLyricsWorker(t *testing.T) {
	store, err := library.Open(filepath.Join(t.TempDir(), "service-close.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	engine := &closeWaitLyricsEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, started: make(chan struct{}), stopped: make(chan struct{})}
	s := service.New(t.Context(), store, engine, t.TempDir(), "a")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	finished := make(chan struct{})
	ctx := t.Context()
	go func() {
		defer close(finished)
		_, _ = s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{Parts: music.LyricsPart})
	}()
	select {
	case <-engine.started:
	case <-time.After(3 * time.Second):
		t.Fatal("public lyrics worker did not start")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-engine.stopped:
	default:
		t.Fatal("Service.Close returned before lyrics worker stopped")
	}
	<-finished
}
