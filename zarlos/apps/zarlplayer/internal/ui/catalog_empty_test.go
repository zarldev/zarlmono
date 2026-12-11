package ui_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestCatalogSearchEmptyAndRequestError(t *testing.T) {
	s := &retrievalUIService{}
	catalogLocalMiss(s)
	s.set(music.COLLECTION, music.CatalogSearchID, music.Result{Value: music.CatalogPage{Complete: true, NextOffset: -1}})
	d := publicSession(t, s)
	submitCatalog(d)
	d.has("no results")
	d.key("/")
	s.mu.Lock()
	s.snapshots[music.COLLECTION][music.CatalogSearchID] = retrievalSnapshot{err: music.ErrLibraryAuthorizationRequired}
	s.mu.Unlock()
	d.key("enter")
	d.has("no results", "m → Authorize saved library")
}

func TestCatalogSearchFromArtworkAndMenu(t *testing.T) {
	d, s := catalogFixture(t)
	d.key("f")
	d.key("/")
	d.has("search · local first")
	d.key("esc")
	d.has("░░░")
	d.key("m")
	d.key("end")
	d.key("enter")
	d.has("search · local first")
	d.key("u")
	d.key("enter")
	if len(s.requests(music.COLLECTION, music.CatalogSearchID)) != 1 {
		t.Fatal("menu search not dispatched")
	}
	d.key("backspace")
	d.has("playlists")
}
