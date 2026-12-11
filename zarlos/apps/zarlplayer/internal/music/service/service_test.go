package service_test

import (
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestAbsoluteControlsAndQueuePreservation(t *testing.T) {
	fixture := newServiceFixture(t)
	s, e := fixture.Service, fixture.engine
	ctx := t.Context()
	list := externalTracks()
	if err := s.Play(ctx, list, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Action(ctx, music.Action{Kind: "volume", Value: 55}); err != nil {
		t.Fatal(err)
	}
	if e.Snapshot().Volume != 55 {
		t.Fatal("volume interpreted as delta")
	}
	if err := s.Action(ctx, music.Action{Kind: "seek", Value: 5000}); err != nil {
		t.Fatal(err)
	}
	if e.Snapshot().PositionMS != 5000 {
		t.Fatal("seek interpreted as delta")
	}
	queued := music.Track{URI: "q", Title: "Explicit"}
	s.Action(ctx, music.Action{Kind: "enqueue", Track: queued})
	if err := s.Play(ctx, list, 1); err != nil {
		t.Fatal(err)
	}
	if len(s.Snapshot().Queue) != 1 {
		t.Fatal("context change cleared explicit queue")
	}
	s.Action(ctx, music.Action{Kind: "next"})
	if e.Snapshot().Track.URI != "q" {
		t.Fatal("explicit queue not next")
	}
	s.Action(ctx, music.Action{Kind: "next"})
	if e.Snapshot().Track.URI != "c" {
		t.Fatal("context remainder lost")
	}
}

func TestPreviousRestoresContextPosition(t *testing.T) {
	fixture := newServiceFixture(t)
	s, e := fixture.Service, fixture.engine
	ctx := t.Context()
	s.Play(ctx, externalTracks(), 0)
	s.Action(ctx, music.Action{Kind: "next"})
	s.Action(ctx, music.Action{Kind: "previous"})
	if e.Snapshot().Track.URI != "a" {
		t.Fatal("previous")
	}
	s.Action(ctx, music.Action{Kind: "next"})
	if e.Snapshot().Track.URI != "b" {
		t.Fatal("next skipped after previous")
	}
}

func TestFailedQueuePlayDoesNotLoseUserAddition(t *testing.T) {
	fixture := newServiceFixture(t)
	s, e := fixture.Service, fixture.engine
	ctx := t.Context()
	s.Play(ctx, externalTracks(), 0)
	s.Action(ctx, music.Action{Kind: "enqueue", Track: music.Track{URI: "q"}})
	e.mu.Lock()
	e.fail = true
	e.mu.Unlock()
	if s.Action(ctx, music.Action{Kind: "next"}) == nil {
		t.Fatal("expected failure")
	}
	if len(s.Snapshot().Queue) != 1 {
		t.Fatal("failed playback consumed queue")
	}
}

func TestAutomaticNextAndClose(t *testing.T) {
	fixture := newServiceFixture(t)
	s, e := fixture.Service, fixture.engine
	s.Play(t.Context(), externalTracks(), 0)
	e.mu.Lock()
	e.state.Ended = true
	e.state.Playing = false
	e.mu.Unlock()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if e.Snapshot().Track.URI == "b" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if e.Snapshot().Track.URI != "b" {
		t.Fatal("natural completion did not advance")
	}

	// Hold the monitor inside its engine call. Close must join it before returning.
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	engineClosed := make(chan struct{})
	e.mu.Lock()
	e.snapshotEntered = entered
	e.snapshotRelease = release
	e.closeObserved = engineClosed
	e.mu.Unlock()
	select {
	case <-entered:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("monitor did not poll engine")
	}
	closed := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		closed <- s.Close()
		close(finished)
	}()
	// Always unblock and join the owned Close call, even on an assertion failure.
	var released sync.Once
	t.Cleanup(func() {
		released.Do(func() { close(release) })
		<-finished
	})
	select {
	case <-engineClosed:
	case <-time.After(time.Second):
		t.Fatal("close did not reach engine")
	}
	select {
	case <-finished:
		t.Fatal("close returned while monitor was in engine Snapshot")
	default:
	}
	released.Do(func() { close(release) })
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
}

func TestRepeatedConnectDoesNotResetContext(t *testing.T) {
	fixture := newServiceFixture(t)
	s, e := fixture.Service, fixture.engine
	s.Play(t.Context(), externalTracks(), 0)
	s.Action(t.Context(), music.Action{Kind: "enqueue", Track: music.Track{URI: "q"}})
	if err := s.Connect(t.Context(), "ignored", nil); err != nil {
		t.Fatal(err)
	}
	if !e.Snapshot().Playing || len(s.Snapshot().Queue) != 1 {
		t.Fatal("connect reset active player")
	}
}

func TestCanonicalURI(t *testing.T) {
	id := "0123456789012345678901"
	for _, input := range []string{"spotify:playlist:" + id, "https://open.spotify.com/playlist/" + id + "?si=ignored", "https://open.spotify.com/intl-fr/playlist/" + id} {
		got, err := service.CanonicalURI(input)
		if err != nil || got != "spotify:playlist:"+id {
			t.Fatalf("%s: %s %v", input, got, err)
		}
	}
	for _, input := range []string{"https://evil.invalid/playlist/" + id, "spotify:playlist:../../bad", "file:///etc/passwd"} {
		if _, err := service.CanonicalURI(input); err == nil {
			t.Fatal("invalid URI accepted", input)
		}
	}
}
