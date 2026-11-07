package service_test

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

type externalCountingTrackEngine struct {
	*fixtureEngine
	calls atomic.Int32
	track music.Track
}

func (e *externalCountingTrackEngine) Resolve(_ context.Context, uri string) (music.Playlist, error) {
	e.calls.Add(1)
	return music.Playlist{Tracks: []music.Track{e.track}}, nil
}

func TestGetTrackMissPersistsAcrossReopen(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "store.sqlite")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	engine := &externalCountingTrackEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, track: music.Track{URI: uri, Title: "Resolved"}}
	s := service.New(ctx, store, engine, t.TempDir(), "a")
	r, err := s.Get(ctx, music.TRACK, uri, music.Query{})
	if err != nil || r.Value.(music.TrackDetails).Track.Title != "Resolved" || engine.calls.Load() != 1 {
		t.Fatalf("resolve: %+v %v", r, err)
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
	defer store.Close()
	fresh := &externalCountingTrackEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, track: engine.track}
	reopened := service.New(ctx, store, fresh, t.TempDir(), "a")
	t.Cleanup(func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	})
	r, err = reopened.Get(ctx, music.TRACK, uri, music.Query{})
	if err != nil || r.Value.(music.TrackDetails).Track.Title != "Resolved" || fresh.calls.Load() != 0 {
		t.Fatalf("reopen: %+v %v", r, err)
	}
}
