package ui_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func catalogLocalMiss(s *retrievalUIService) {
	s.set(music.COLLECTION, "search", music.Result{Value: music.CollectionDetails{}, State: music.ReadState{State: music.Ready, Parts: music.Metadata}})
}

func catalogFixture(t *testing.T) (*driver, *retrievalUIService) {
	t.Helper()
	s := &retrievalUIService{}
	catalogLocalMiss(s)
	s.set(music.COLLECTION, music.CatalogSearchID, music.Result{Value: music.CatalogPage{
		Artists: []music.CatalogItem{{Ref: music.Ref{Kind: music.ARTIST, ID: "spotify:artist:0000000000000000000001"}, Name: "Unsaved Singer"}},
		Albums:  []music.CatalogItem{{Ref: music.Ref{Kind: music.ALBUM, ID: "spotify:album:one"}, Name: "Unsaved Record"}},
		Tracks:  []music.Track{{URI: "spotify:track:one", Title: "Unsaved Song"}}, Complete: true, NextOffset: -1,
	}})
	return publicSession(t, s), s
}

func submitCatalog(d *driver) {
	d.key("s")
	for _, r := range "unsaved" {
		d.key(string(r))
	}
	d.key("enter")
}

func TestCatalogSearchPublicSessionNavigationAndActions(t *testing.T) {
	d, s := catalogFixture(t)
	submitCatalog(d)
	d.has("Unsaved Singer", "Unsaved Record", "Unsaved Song")
	calls := s.requests(music.COLLECTION, music.CatalogSearchID)
	if len(calls) != 1 || calls[0].Search != "unsaved" || calls[0].Parts != music.Metadata || calls[0].Offset != 0 || calls[0].Policy != music.PreferLocal {
		t.Fatalf("catalog query: %+v", calls)
	}
	d.key("enter")
	if len(s.requests(music.ARTIST, "spotify:artist:0000000000000000000001")) == 0 {
		t.Fatal("unsaved artist was not opened")
	}
	d.key("backspace")
	d.has("Unsaved Singer")
	d.key("tab")
	d.key("enter")
	if len(s.requests(music.ALBUM, "spotify:album:one")) == 0 {
		t.Fatal("unsaved album was not opened")
	}
	d.key("backspace")
	d.key("tab")
	d.key("e")
	if len(s.actions) != 1 || s.actions[0].Track.URI != "spotify:track:one" {
		t.Fatalf("enqueue: %+v", s.actions)
	}
	d.key("enter")
	d.has("Unsaved Song")
}

func TestCatalogSearchInputDoesNotFilterSavedLibrary(t *testing.T) {
	d, _ := catalogFixture(t)
	d.key("/")
	d.key("s")
	d.key("j")
	d.key("x")
	d.key("esc")
	d.key("s")
	d.has("search · local first")
	// Both bindings reopen the same local-first editor without submitting a query.
	d.key("esc")
	submitCatalog(d)
	d.key("backspace")
	d.key("s")
	d.has("search · local first")
}
