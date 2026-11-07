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

type volumeOnlyEngine struct {
	fixtureEngine
	metadataCalls atomic.Int32
}

func (e *volumeOnlyEngine) Resolve(context.Context, string) (music.Playlist, error) {
	e.metadataCalls.Add(1)
	return music.Playlist{}, nil
}
func (e *volumeOnlyEngine) CheckVersion(context.Context, string) (string, error) {
	e.metadataCalls.Add(1)
	return "", nil
}
func (e *volumeOnlyEngine) Discover(context.Context) ([]music.Playlist, error) {
	e.metadataCalls.Add(1)
	return nil, nil
}
func (e *volumeOnlyEngine) DiscoverSaved(context.Context, string) ([]music.SavedItem, error) {
	e.metadataCalls.Add(1)
	return nil, nil
}

func TestVolumeActionNeverResolvesRefreshesOrDiscovers(t *testing.T) {
	store, err := library.Open(filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	e := &volumeOnlyEngine{fixtureEngine: fixtureEngine{state: music.Playback{Ready: true, Playing: true, Volume: 50, Account: "a", Track: music.Track{URI: "playing"}}}}
	s := service.New(t.Context(), store, e, t.TempDir(), "a")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	for _, value := range []int64{55, 50, 100, 0} {
		if err := s.Action(t.Context(), music.Action{Kind: "volume", Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	if e.metadataCalls.Load() != 0 || e.Snapshot().Volume != 0 {
		t.Fatal("app volume triggered metadata or failed to update")
	}
}
