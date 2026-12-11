package service_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestPlaybackArtworkPersistsOnClose(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "library.sqlite")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	p := music.Playlist{ID: playbackPlaylistID("p"), Name: "p", Tracks: []music.Track{{URI: uri, ImageURL: "small"}}}
	if err := store.Put(ctx, "a", p); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UTC()
	engine := &playbackContractEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, observed: music.Track{URI: uri, ImageURL: "large", MetadataCheckedAt: stamp}}
	s := service.New(ctx, store, engine, dir, "a")
	if _, err := s.PlayEntity(ctx, music.PLAYLIST, playbackPlaylistID("p"), music.PlayOptions{}); err != nil {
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
	got, err := store.Get(ctx, "a", playbackPlaylistID("p"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Tracks[0].ImageURL != "large" {
		t.Fatalf("art reference not durable: %+v", got.Tracks)
	}
	cached, err := store.GetTrackMetadata(ctx, "a", []string{uri})
	if err != nil {
		t.Fatal(err)
	}
	if cached[uri].Track.ImageURL != "large" {
		t.Fatalf("object metadata not durable: %+v", cached)
	}
}

func TestPlaybackMetadataAdmission(t *testing.T) {
	s := newServiceFixture(t)
	ctx := t.Context()
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	now := time.Now().UTC()
	for _, caseState := range []struct {
		account string
		stamp   time.Time
	}{{"b", now}, {"a", time.Time{}}, {"a", now.Add(time.Hour)}} {
		s.engine.mu.Lock()
		s.engine.state = music.Playback{Ready: true, Account: caseState.account, Track: music.Track{URI: uri, ImageURL: "url", MetadataCheckedAt: caseState.stamp}, Ended: true}
		s.engine.mu.Unlock()
		if err := s.Action(ctx, music.Action{Kind: "resume"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Service.Close(); err != nil {
		t.Fatal(err)
	}
	cached, err := s.store.GetTrackMetadata(ctx, "a", []string{uri})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cached[uri]; ok {
		t.Fatalf("unverified artwork admitted: %+v", cached)
	}
}
