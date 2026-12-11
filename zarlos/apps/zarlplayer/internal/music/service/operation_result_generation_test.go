package service_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

func TestResourceFlightResultBelongsToCompletion(t *testing.T) {
	flights, _, _ := newOperationFlights(t)
	key := "a|lyrics|completion"
	a, err := flights.Acquire(t.Context(), key, operations.Policy{}, false, func(context.Context) (service.ResourceOutcome, error) {
		return service.ResourceOutcome{}, music.ErrLyricsInvalid
	})
	if err != nil {
		t.Fatal(err)
	}
	<-a.Done()
	blocked := make(chan struct{})
	b, err := flights.Acquire(t.Context(), key, operations.Policy{}, false, func(ctx context.Context) (service.ResourceOutcome, error) {
		select {
		case <-blocked:
			return service.ResourceOutcome{Lyrics: music.LyricsComponent{State: music.Ready}}, nil
		case <-ctx.Done():
			return service.ResourceOutcome{}, ctx.Err()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.Done() == b.Done() || !errors.Is(a.Err(), music.ErrLyricsInvalid) {
		t.Fatal("replacement overwrote earlier completion")
	}
	close(blocked)
	<-b.Done()
	if b.Snapshot().Lyrics.State != music.Ready || a.Snapshot().Lyrics.State == music.Ready {
		t.Fatal("replacement result missing or overwrote prior completion")
	}
	a.Release()
	b.Release()
	if got := flights.Retained(); got != 0 {
		t.Fatalf("completed results retained after release: %d", got)
	}
}

func TestResourceFlightBackgroundJoinAndBoundedRegistry(t *testing.T) {
	flights, _, _ := newOperationFlights(t)
	block := make(chan struct{})
	key := "a|lyrics|background-join"
	a, err := flights.Acquire(t.Context(), key, operations.Policy{}, true, func(_ context.Context) (service.ResourceOutcome, error) {
		<-block
		return service.ResourceOutcome{Lyrics: music.LyricsComponent{State: music.Unavailable}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Release()
	b, err := flights.Acquire(t.Context(), key, operations.Policy{}, false, func(context.Context) (service.ResourceOutcome, error) {
		t.Error("join callback ran")
		return service.ResourceOutcome{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.Done() != b.Done() {
		t.Fatal("background join lost completion identity")
	}
	close(block)
	<-b.Done()
	if b.Snapshot().Lyrics.State != music.Unavailable {
		t.Fatal("joined result missing")
	}
	b.Release()
	for i := range 100 {
		key := fmt.Sprintf("a|track|result-%d", i)
		f, err := flights.Acquire(t.Context(), key, operations.Policy{}, false, func(context.Context) (service.ResourceOutcome, error) { return service.ResourceOutcome{}, nil })
		if err != nil {
			t.Fatal(err)
		}
		<-f.Done()
		f.Release()
	}
	if got := flights.Retained(); got != 0 {
		t.Fatalf("completed flights retained: %d", got)
	}
}

func TestResourceAdmissionProducesTypedLyricsResult(t *testing.T) {
	s, store, engine := newMigrationLyricsFixture(t)
	retry := time.Now().Add(time.Minute)
	if err := store.PutOperationFailure(t.Context(), "a|lyrics|"+migratedLyricsA, retry); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		r, err := s.Get(t.Context(), music.LYRICS, migratedLyricsA, music.Query{Parts: music.LyricsPart})
		if err != nil {
			t.Fatal(err)
		}
		c := r.Value.(music.LyricsDetails).LyricsComponent
		if c.State != music.Unavailable || c.Problem == nil || c.Problem.Category != "timeout" || c.Problem.Status != "retrieval deadline exhausted" || c.Problem.HTTPStatus != 0 || !c.Problem.RetryAt.Equal(retry) || r.Updated != nil {
			t.Fatalf("budget projection: %+v", r)
		}
	}
	if engine.count() != 0 {
		t.Fatal("backoff initiated provider call")
	}
}

func TestResourceCapacityProducesTypedLyricsResult(t *testing.T) {
	s, _, engine := newMigrationLyricsFixture(t)
	engine.entered = make(chan struct{}, 64)
	engine.release = make(chan struct{})
	var release sync.Once
	unblock := func() { release.Do(func() { close(engine.release) }) }
	t.Cleanup(unblock)
	finished := make(chan struct{}, 64)
	ctx := t.Context()
	for i := range 64 {
		uri := fmt.Sprintf("spotify:track:%022d", i+100)
		go func() {
			defer func() { finished <- struct{}{} }()
			_, _ = s.Get(ctx, music.LYRICS, uri, music.Query{Parts: music.LyricsPart})
		}()
	}
	for range 64 {
		select {
		case <-engine.entered:
		case <-time.After(3 * time.Second):
			t.Fatal("64 public Get calls did not occupy shared capacity")
		}
	}
	r, err := s.Get(t.Context(), music.LYRICS, migratedLyricsA, music.Query{Parts: music.LyricsPart})
	if err != nil {
		t.Fatal(err)
	}
	c := r.Value.(music.LyricsDetails).LyricsComponent
	if c.State != music.Unavailable || c.Problem == nil || c.Problem.Category != "capacity" || r.Updated != nil || !c.Problem.RetryAt.After(time.Now()) {
		t.Fatalf("capacity projection: %+v", r)
	}
	if engine.count() != 64 {
		t.Fatal("capacity initiated provider call")
	}
	unblock()
	for range 64 {
		<-finished
	}
}
