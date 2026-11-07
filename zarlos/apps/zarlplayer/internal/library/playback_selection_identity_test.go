package library_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestPlaybackSelectionRetainsProviderNeutralIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "selection.db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	id := "alternative:track:CaseSensitiveOne"
	p := music.PlaybackSelection{TrackURI: id, Tracks: []music.Track{{URI: id, Title: "Track CASE"}}, Index: 0, PlayedAt: time.Now().UTC()}
	if err := s.PutPlaybackSelection(t.Context(), "alternative-account", p); err != nil {
		s.Close()
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, found, err := s.GetPlaybackSelection(t.Context(), "alternative-account")
	if err != nil || !found || got.TrackURI != id {
		t.Fatalf("storage imposed a Spotify identity on local playback facts: %+v %t %v", got, found, err)
	}
}
