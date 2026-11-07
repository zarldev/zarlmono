package service_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func lastPlayed(t *testing.T, s *serviceFixture) music.Result {
	t.Helper()
	r, err := s.Get(t.Context(), music.COLLECTION, "last-played", music.Query{Policy: music.LocalOnly, Parts: music.Metadata})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestLastPlayedLocalGetAndAdvances(t *testing.T) {
	s := newServiceFixture(t)
	ctx := t.Context()
	uri, other, queued := "spotify:track:0123456789ABCDEFGHIJKL", "spotify:track:0123456789ABCDEFGHIJKM", "spotify:track:0123456789ABCDEFGHIJKN"
	list := []music.Track{{URI: uri, Title: "first"}, {URI: other, Title: "second"}, {URI: uri, Title: "duplicate"}}
	putPlaybackPlaylist(t, s, "selection", list)
	if _, err := s.PlayEntity(ctx, music.PLAYLIST, playbackPlaylistID("selection"), music.PlayOptions{Index: 2}); err != nil {
		t.Fatal(err)
	}
	p := lastPlayed(t, s).Value.(music.PlaybackSelection)
	if p.Index != 2 || len(p.Tracks) != 3 || p.TrackURI != uri {
		t.Fatalf("initial: %+v", p)
	}
	p.Tracks[0].Title = "changed"
	if p = lastPlayed(t, s).Value.(music.PlaybackSelection); p.Tracks[0].Title != "first" {
		t.Fatalf("Get aliased: %+v", p)
	}
	for _, step := range []struct {
		kind  string
		index int
		uri   string
	}{{"previous", 1, other}, {"next", 2, uri}} {
		if err := s.Action(ctx, music.Action{Kind: step.kind}); err != nil {
			t.Fatal(err)
		}
		if p = lastPlayed(t, s).Value.(music.PlaybackSelection); p.Index != step.index || p.TrackURI != step.uri {
			t.Fatalf("%s: %+v", step.kind, p)
		}
	}
	s.engine.mu.Lock()
	s.engine.fail = true
	s.engine.mu.Unlock()
	if _, err := s.PlayEntity(ctx, music.PLAYLIST, playbackPlaylistID("selection"), music.PlayOptions{}); err == nil {
		t.Fatal("failed playback accepted")
	}
	if p = lastPlayed(t, s).Value.(music.PlaybackSelection); p.Index != 2 {
		t.Fatalf("failed play overwrote: %+v", p)
	}
	s.engine.mu.Lock()
	s.engine.fail = false
	s.engine.mu.Unlock()
	if err := s.Action(ctx, music.Action{Kind: "enqueue", Track: music.Track{URI: queued, Title: "queued"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Action(ctx, music.Action{Kind: "next"}); err != nil {
		t.Fatal(err)
	}
	if p = lastPlayed(t, s).Value.(music.PlaybackSelection); p.Index != 0 || len(p.Tracks) != 1 || p.TrackURI != queued {
		t.Fatalf("queued singleton: %+v", p)
	}
}

func TestLastPlayedFreshAccountAndReopen(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "library.sqlite")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	engine := &fixtureEngine{state: music.Playback{Ready: false}}
	s := service.New(ctx, store, engine, dir, "a")
	read := func() music.Result {
		t.Helper()
		r, e := s.Get(ctx, music.COLLECTION, "last-played", music.Query{Policy: music.LocalOnly, Parts: music.Metadata})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	if r := read(); r.State.State != music.Unavailable || r.Value.(music.PlaybackSelection).Index != -1 {
		t.Fatalf("fresh account: %+v", r)
	}
	stamp := time.Now().UTC()
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	if err := store.PutPlaybackSelection(ctx, "a", music.PlaybackSelection{TrackURI: uri, Tracks: []music.Track{{URI: uri}}, Index: 0, PlayedAt: stamp}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	engine = &fixtureEngine{state: music.Playback{Ready: false}}
	connected := &playbackAccountEngine{fixtureEngine: engine, account: "b"}
	s = service.New(ctx, store, connected, dir, "a")
	t.Cleanup(func() { _ = s.Close() })
	if r := read(); r.State.State != music.Ready || !r.State.VerifiedAt.Equal(stamp) {
		t.Fatalf("reopened: %+v", r)
	}
	// Connect installs the engine's verified b identity on the service.
	if err := s.Connect(ctx, "", nil); err != nil {
		t.Fatal(err)
	}
	if r := read(); r.State.State != music.Unavailable {
		t.Fatalf("other account: %+v", r)
	}
}

func TestLastPlayedMonitorAdvanceAndSaveWarning(t *testing.T) {
	s := newServiceFixture(t)
	ctx := t.Context()
	uri, next := "spotify:track:0123456789ABCDEFGHIJKL", "spotify:track:0123456789ABCDEFGHIJKM"
	putPlaybackPlaylist(t, s, "monitor", []music.Track{{URI: uri}, {URI: next}})
	if _, err := s.PlayEntity(ctx, music.PLAYLIST, playbackPlaylistID("monitor"), music.PlayOptions{}); err != nil {
		t.Fatal(err)
	}
	s.engine.mu.Lock()
	s.engine.state.Ended = true
	s.engine.state.Playing = false
	s.engine.mu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for {
		p := lastPlayed(t, s).Value.(music.PlaybackSelection)
		if p.Index == 1 && p.TrackURI == next {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("monitor did not persist: %+v", p)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// A malformed native URI can play, but cannot overwrite the durable selection.
	putPlaybackPlaylist(t, s, "invalid", []music.Track{{URI: "invalid-native-track"}})
	if _, err := s.PlayEntity(ctx, music.PLAYLIST, playbackPlaylistID("invalid"), music.PlayOptions{}); err != nil {
		t.Fatalf("save failure became audio failure: %v", err)
	}
	if p := lastPlayed(t, s).Value.(music.PlaybackSelection); p.TrackURI != next {
		t.Fatalf("failed write replaced prior row: %+v", p)
	}
	r, err := s.Get(ctx, music.LOGS, "runtime", music.Query{Policy: music.LocalOnly, Parts: music.Metadata})
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range r.Value.(music.LogDetails).Entries {
		if entry.Operation == "save last selection" && entry.Level == "warning" {
			return
		}
	}
	t.Fatal("missing controlled save warning")
}
