package service_test

import (
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

type albumAccountChange struct {
	*fixtureEngine
	reads atomic.Int32
}

func (e *albumAccountChange) Snapshot() music.Playback {
	state := e.fixtureEngine.Snapshot()
	if e.reads.Add(1) >= 2 {
		state.Account = "different-account"
	}
	return state
}

func TestAlbumPaneRechecksIdentityAfterLocalRead(t *testing.T) {
	store, err := library.Open(filepath.Join(t.TempDir(), "album.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := store.Put(t.Context(), "a", music.Playlist{ID: externalAlbum, Name: "Private album", FetchedAt: time.Now(), Tracks: []music.Track{{Title: "Private track"}}}); err != nil {
		t.Fatal(err)
	}
	changing := &albumAccountChange{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}}
	s := service.New(t.Context(), store, changing, t.TempDir(), "a")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	got, err := s.Get(t.Context(), music.ALBUM, externalAlbum, music.Query{Parts: music.Metadata | music.Tracks})
	if !errors.Is(err, service.ErrLibraryNotConnected) || got.Value != nil {
		t.Fatalf("account changed while reading cached album: %+v %v", got, err)
	}
}
