package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

type refreshSavedEngine struct {
	*fixtureEngine
	items []music.SavedItem
}

func (e *refreshSavedEngine) DiscoverSaved(context.Context, string) ([]music.SavedItem, error) {
	return e.items, nil
}

type refreshSavedAccess struct{ items []music.SavedItem }

func (a *refreshSavedAccess) DiscoverSaved(_ context.Context, _, kind string) ([]music.SavedItem, error) {
	if kind == "artists" {
		return a.items, nil
	}
	return nil, nil
}
func (*refreshSavedAccess) Close() error { return nil }

type refreshCatalogEngine struct {
	*fixtureEngine
	lists []music.Playlist
}

func (e *refreshCatalogEngine) Discover(context.Context) ([]music.Playlist, error) {
	return e.lists, nil
}

func waitCollectionMigration(t *testing.T, s *service.Service, check func(music.CollectionDetails) bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		r, err := s.Get(ctx, music.COLLECTION, "saved", music.Query{Parts: music.Metadata})
		if err == nil {
			if details, ok := r.Value.(music.CollectionDetails); ok && check(details) {
				return
			}
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("collection commit not visible: %+v %v", r, err)
		}
	}
}

func TestSavedCommitInvalidatesPrimedCollectionMemo(t *testing.T) {
	f := newServiceFixture(t)
	old := []music.SavedItem{{ID: "spotify:artist:1111111111111111111111", Name: "Old artist"}}
	if err := f.store.PutSavedCatalog(t.Context(), "a", "artists", old, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := f.store.PutSavedCatalog(t.Context(), "a", "albums", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := f.store.PutCatalog(t.Context(), "a", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	e := &refreshSavedEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, items: []music.SavedItem{{ID: "spotify:artist:0123456789012345678901", Name: "New artist"}}}
	s := service.New(t.Context(), f.store, e, f.dir, "a")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := s.EnableSavedLibrary(&refreshSavedAccess{items: e.items}); err != nil {
		t.Fatal(err)
	}
	q := music.Query{Parts: music.Metadata}
	primed, err := s.Get(t.Context(), music.COLLECTION, "saved", q)
	if err != nil || len(primed.Value.(music.CollectionDetails).Collections.Artists) != 1 || primed.Value.(music.CollectionDetails).Collections.Artists[0].Name != "Old artist" {
		t.Fatalf("prime: %+v %v", primed, err)
	}
	if cached, err := s.Get(t.Context(), music.COLLECTION, "saved", q); err != nil || cached.State.Layer != music.Memory {
		t.Fatalf("memo not fresh: %+v %v", cached, err)
	}
	if _, err := s.Get(t.Context(), music.COLLECTION, "saved", music.Query{Parts: music.Metadata, Policy: music.Revalidate}); err != nil {
		t.Fatal(err)
	}
	waitCollectionMigration(t, s, func(v music.CollectionDetails) bool {
		return len(v.Collections.Artists) == 1 && v.Collections.Artists[0].Name == "New artist"
	})
}

func TestCatalogCommitInvalidatesPrimedCollectionMemo(t *testing.T) {
	f := newServiceFixture(t)
	old := []music.Playlist{{ID: "spotify:playlist:1111111111111111111111", Name: "Old playlist"}}
	if err := f.store.PutCatalog(t.Context(), "a", old, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"artists", "albums"} {
		if err := f.store.PutSavedCatalog(t.Context(), "a", kind, nil, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	e := &refreshCatalogEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, lists: []music.Playlist{{ID: "spotify:playlist:0123456789012345678901", Name: "Saved, not fetched"}}}
	s := service.New(t.Context(), f.store, e, f.dir, "a")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := s.EnableSavedLibrary(&catalogFixture429Access{}); err != nil {
		t.Fatal(err)
	}
	q := music.Query{Parts: music.Metadata}
	primed, err := s.Get(t.Context(), music.COLLECTION, "saved", q)
	if err != nil || len(primed.Value.(music.CollectionDetails).Playlists) != 1 || primed.Value.(music.CollectionDetails).Playlists[0].Name != "Old playlist" {
		t.Fatalf("prime: %+v %v", primed, err)
	}
	if cached, err := s.Get(t.Context(), music.COLLECTION, "saved", q); err != nil || cached.State.Layer != music.Memory {
		t.Fatalf("memo not fresh: %+v %v", cached, err)
	}
	if _, err := s.Get(t.Context(), music.COLLECTION, "saved", music.Query{Parts: music.Metadata, Policy: music.Revalidate}); err != nil {
		t.Fatal(err)
	}
	waitCollectionMigration(t, s, func(v music.CollectionDetails) bool {
		return len(v.Playlists) == 1 && v.Playlists[0].Name == "Saved, not fetched"
	})
}
