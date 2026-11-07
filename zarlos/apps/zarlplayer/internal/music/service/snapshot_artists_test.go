package service_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSnapshotAndPlayingContextDetachArtists(t *testing.T) {
	s := newServiceFixture(t)
	input := []music.Track{
		{URI: "one", Artists: []music.Artist{{Name: "first"}}},
		{URI: "two", Artists: []music.Artist{{Name: "second"}}},
	}
	if err := s.Play(t.Context(), input, 0); err != nil {
		t.Fatal(err)
	}
	input[0].Artists[0].Name = "caller changed"
	input[1].Artists[0].Name = "caller changed"
	if got, _ := s.PlayingContext(); got[0].Artists[0].Name != "first" || got[1].Artists[0].Name != "second" {
		t.Fatal("Play retained caller artist credits")
	}
	if got := s.engine.Snapshot().Track.Artists[0].Name; got != "first" {
		t.Fatal("Play passed caller artist credits to engine", got)
	}
	if err := s.Action(t.Context(), music.Action{Kind: "enqueue", Track: music.Track{URI: "queued", Artists: []music.Artist{{Name: "queue artist"}}}}); err != nil {
		t.Fatal(err)
	}
	state := s.Snapshot()
	state.Track.Artists[0].Name = "changed"
	state.Queue[0].Artists[0].Name = "changed"
	contextTracks, _ := s.PlayingContext()
	contextTracks[0].Artists[0].Name = "changed"
	contextTracks[1].Artists[0].Name = "changed"
	if got := s.Snapshot(); got.Track.Artists[0].Name != "first" || got.Queue[0].Artists[0].Name != "queue artist" {
		t.Fatal("Snapshot aliases internal credits")
	}
	if got, _ := s.PlayingContext(); got[0].Artists[0].Name != "first" || got[1].Artists[0].Name != "second" {
		t.Fatal("PlayingContext aliases internal credits")
	}
	s.engine.mu.Lock()
	s.engine.state.Track = music.Track{URI: "queued", Artists: []music.Artist{{Name: "fallback"}}}
	s.engine.mu.Unlock()
	contextTracks, _ = s.PlayingContext()
	contextTracks[0].Artists[0].Name = "changed"
	if got, _ := s.PlayingContext(); got[0].Artists[0].Name != "fallback" {
		t.Fatal("PlayingContext fallback aliases engine credits")
	}
}
