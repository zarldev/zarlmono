package service_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestPlayingContextIsLocalCopiedAndTracksCurrentIndex(t *testing.T) {
	s := newServiceFixture(t)
	e := s.engine
	if err := s.Play(t.Context(), externalTracks(), 1); err != nil {
		t.Fatal(err)
	}
	contextTracks, index := s.PlayingContext()
	if len(contextTracks) != 3 || index != 1 {
		t.Fatalf("context %v index %d", contextTracks, index)
	}
	contextTracks[0].Title = "mutated"
	again, _ := s.PlayingContext()
	if again[0].Title == "mutated" {
		t.Fatal("context aliases controller state")
	}
	if err := s.Action(t.Context(), music.Action{Kind: "next"}); err != nil {
		t.Fatal(err)
	}
	_, index = s.PlayingContext()
	if index != 2 {
		t.Fatal("current index did not follow next")
	}
	e.mu.Lock()
	e.state.Track = music.Track{URI: "queued", Title: "Addition"}
	e.mu.Unlock()
	contextTracks, index = s.PlayingContext()
	if len(contextTracks) != 1 || index != 0 || contextTracks[0].URI != "queued" {
		t.Fatal("explicit addition mapped to wrong context row")
	}
}

func TestOSPlayPauseActionsAreIdempotent(t *testing.T) {
	s := newServiceFixture(t)
	e := s.engine
	if err := s.Play(t.Context(), externalTracks(), 0); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"pause", "pause", "resume", "resume"} {
		if err := s.Action(t.Context(), music.Action{Kind: kind}); err != nil {
			t.Fatal(err)
		}
		if e.Snapshot().Playing != (kind == "resume") {
			t.Fatalf("%s toggled the wrong way", kind)
		}
	}
}
