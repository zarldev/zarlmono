package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestPlayResolvedRejectsAccountSwitchAtCommandFence(t *testing.T) {
	s := newServiceFixture(t)
	ctx := t.Context()
	old := "spotify:track:0123456789ABCDEFGHIJKL"
	putPlaybackPlaylist(t, s, "old", []music.Track{{URI: old, Artists: []music.Artist{{Name: "old artist"}}}})
	if _, err := s.PlayEntity(ctx, music.PLAYLIST, playbackPlaylistID("old"), music.PlayOptions{}); err != nil {
		t.Fatal(err)
	}
	before := s.engine.Snapshot().Generation
	// Rebuild with the same fixture-owned store and a fake engine that authenticates b.
	if err := s.Service.Close(); err != nil {
		t.Fatal(err)
	}
	e := &playbackAccountEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a", Track: music.Track{URI: old}, Generation: before}}, account: "b"}
	s.Service = service.New(ctx, s.store, e, s.dir, "a")
	t.Cleanup(func() { _ = s.Service.Close() })
	e.mu.Lock()
	e.state.Ready = false
	e.mu.Unlock()
	if err := s.Connect(ctx, "", nil); err != nil {
		t.Fatal(err)
	}
	if got := s.Snapshot(); !got.Ready || got.Account != "b" {
		t.Fatalf("connection: %+v", got)
	}
	if _, err := s.PlayEntity(ctx, music.PLAYLIST, playbackPlaylistID("old"), music.PlayOptions{}); err == nil {
		t.Fatal("stale play accepted")
	}
	if state := e.Snapshot(); state.Generation != before || state.Track.URI != old {
		t.Fatalf("stale play touched engine: %+v", state)
	}
	if r, err := s.Get(ctx, music.COLLECTION, "last-played", music.Query{Policy: music.LocalOnly, Parts: music.Metadata}); err != nil || r.State.State != music.Unavailable {
		t.Fatalf("new account selection: %+v %v", r, err)
	}
}

func TestPlayResolvedCanceledAtCommandFence(t *testing.T) {
	s := newServiceFixture(t)
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	putPlaybackPlaylist(t, s, "cancel", []music.Track{{URI: uri}})
	before := s.engine.Snapshot().Generation
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.PlayEntity(ctx, music.PLAYLIST, playbackPlaylistID("cancel"), music.PlayOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled play: %v", err)
	}
	if state := s.engine.Snapshot(); state.Generation != before {
		t.Fatalf("canceled play touched engine: %+v", state)
	}
}

func TestPlayResolvedNormalContextCopiesArtistsAndDuplicates(t *testing.T) {
	s := newServiceFixture(t)
	ctx := t.Context()
	first, second := "spotify:track:0123456789ABCDEFGHIJKL", "spotify:track:0123456789ABCDEFGHIJKM"
	input := []music.Track{{URI: first, Artists: []music.Artist{{Name: "original"}}}, {URI: second}, {URI: first, Artists: []music.Artist{{Name: "original"}}}}
	putPlaybackPlaylist(t, s, "copies", input)
	if _, err := s.PlayEntity(ctx, music.PLAYLIST, playbackPlaylistID("copies"), music.PlayOptions{}); err != nil {
		t.Fatal(err)
	}
	input[0].Artists[0].Name = "changed"
	input[2].Artists[0].Name = "changed"
	p := lastPlayed(t, s).Value.(music.PlaybackSelection)
	if len(p.Tracks) != 3 || p.Tracks[0].Artists[0].Name != "original" || p.Tracks[2].Artists[0].Name != "original" {
		t.Fatalf("queue aliases caller: %+v", p)
	}
	for _, uri := range []string{second, first} {
		if err := s.Action(ctx, music.Action{Kind: "next"}); err != nil || s.Snapshot().Track.URI != uri {
			t.Fatalf("next %s: %v, %+v", uri, err, s.Snapshot())
		}
	}
}
