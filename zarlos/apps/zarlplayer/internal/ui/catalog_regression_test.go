package ui_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestCatalogCachedRefreshProblemKeepsHitsAndPausesPaging(t *testing.T) {
	s := &retrievalUIService{}
	catalogLocalMiss(s)
	s.set(music.COLLECTION, music.CatalogSearchID, music.Result{
		Value: music.CatalogPage{Artists: []music.CatalogItem{{Ref: music.Ref{ID: "artist-one"}, Name: "Cached Singer"}}, NextOffset: 10},
		State: music.ReadState{State: music.Stale, RefreshProblem: &music.Problem{HTTPStatus: 429, Status: "secret raw response body", Operation: "secret operation"}},
	})
	d := publicSession(t, s)
	submitCatalog(d)
	d.has("Cached Singer", "cached catalog results", "429")
	if strings.Contains(d.view(), "secret raw response body") || strings.Contains(d.view(), "secret operation") {
		t.Fatalf("unsafe catalog warning: %s", d.view())
	}
	for range 4 {
		d.pulse()
	}
	if got := s.requests(music.COLLECTION, music.CatalogSearchID); len(got) != 1 {
		t.Fatalf("stale page automatically fetched: %+v", got)
	}
}

func TestCatalogFirstMissAuthorizationAndRawErrorAreSafe(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"authorization", music.ErrLibraryAuthorizationRequired, "m → Authorize saved library"},
		{"untrusted", errors.New("secret raw response body"), "catalog search unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &retrievalUIService{}
			catalogLocalMiss(s)
			s.set(music.COLLECTION, music.CatalogSearchID, music.Result{})
			s.mu.Lock()
			s.snapshots[music.COLLECTION][music.CatalogSearchID] = retrievalSnapshot{err: tc.err}
			s.mu.Unlock()
			d := publicSession(t, s)
			submitCatalog(d)
			d.has(tc.want)
			if strings.Contains(d.view(), "secret raw response body") {
				t.Fatalf("raw error leaked: %s", d.view())
			}
		})
	}
}

type duplicateCatalogService struct {
	retrievalUIService
	offsets []int
	problem *music.Problem
}

func (s *duplicateCatalogService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.COLLECTION && id == "search" {
		return music.Result{Value: music.CollectionDetails{}, State: music.ReadState{State: music.Ready, Parts: music.Metadata}}, nil
	}
	if kind != music.COLLECTION || id != music.CatalogSearchID {
		return s.retrievalUIService.Get(ctx, kind, id, q)
	}
	s.offsets = append(s.offsets, q.Offset)
	artist := music.CatalogItem{Ref: music.Ref{ID: "artist-one"}, Name: "First Singer"}
	album := music.CatalogItem{Ref: music.Ref{ID: "album-one"}, Name: "First Album"}
	track := music.Track{URI: "track-one", Title: "First Song"}
	p := music.CatalogPage{Artists: []music.CatalogItem{artist}, Albums: []music.CatalogItem{album}, Tracks: []music.Track{track}, NextOffset: 10}
	if q.Offset != 0 {
		artist.Name, album.Name, track.Title = "Duplicate Singer", "Duplicate Album", "Duplicate Song"
		p.Artists = append(p.Artists, artist, music.CatalogItem{Ref: music.Ref{ID: "artist-two"}, Name: "Second Singer"})
		p.Albums = append(p.Albums, album, music.CatalogItem{Ref: music.Ref{ID: "album-two"}, Name: "Second Album"})
		p.Tracks = append(p.Tracks, track, music.Track{URI: "track-two", Title: "Second Song"})
		p.NextOffset, p.Complete = -1, true
		if s.problem != nil {
			p.NextOffset, p.Complete = 20, false
		}
	}
	state := music.ReadState{}
	if q.Offset != 0 && s.problem != nil {
		state = music.ReadState{State: music.Stale, RefreshProblem: s.problem}
	}
	return music.Result{Value: p, State: state}, nil
}

func TestCatalogPagedAppendDeduplicatesExactIDs(t *testing.T) {
	s := &duplicateCatalogService{}
	d := retrievalSession(t, s)
	submitCatalog(d)
	d.key("j") // arm near-end paging; the first page has one hit per column
	d.has("Second Singer", "Second Album", "Second Song", "2 artists · 2 albums · 2 tracks")
	if strings.Contains(d.view(), "Duplicate Singer") || strings.Contains(d.view(), "Duplicate Album") || strings.Contains(d.view(), "Duplicate Song") {
		t.Fatalf("duplicate identity displayed: %s", d.view())
	}
	if len(s.offsets) != 2 || s.offsets[0] != 0 || s.offsets[1] != 10 {
		t.Fatalf("unexpected pagination: %v", s.offsets)
	}
}

func TestCatalogPagedCachedRefreshRetainsHitsWithoutAutomaticNextPage(t *testing.T) {
	s := &duplicateCatalogService{problem: &music.Problem{HTTPStatus: 429, Status: "secret raw response body"}}
	d := retrievalSession(t, s)
	submitCatalog(d)
	d.key("j")
	d.has("First Singer", "Second Singer", "cached catalog results", "429")
	for range 4 {
		d.pulse()
	}
	if len(s.offsets) != 2 || strings.Contains(d.view(), "secret raw response body") {
		t.Fatalf("unsafe or repeated cached page: offsets=%v view=%s", s.offsets, d.view())
	}
}
