package ui_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type cooldownRetrievalService struct {
	retrievalUIService
	mu     sync.Mutex
	reads  []music.Query
	cached map[int]music.AlbumPage
}

func (s *cooldownRetrievalService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind != music.ARTIST {
		return s.retrievalUIService.Get(ctx, kind, id, q)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads = append(s.reads, q)
	page, ok := s.cached[q.Offset]
	if !ok {
		return music.Result{Value: music.ArtistDetails{Albums: music.AlbumPage{ArtistURI: id, Offset: q.Offset}}, State: music.ReadState{State: music.Pending, Layer: music.Local, RefreshProblem: &music.Problem{HTTPStatus: 429}}}, nil
	}
	state := music.ReadState{State: music.Ready, Layer: music.Local, Parts: q.Parts}
	if q.Offset > 0 || q.Policy == music.Revalidate {
		state.RefreshProblem = &music.Problem{HTTPStatus: 429, Operation: "artist albums", FromCooldown: true}
	}
	return music.Result{Value: music.ArtistDetails{Albums: page}, State: state}, nil
}
func cachedArtistPage(offset, next int) music.AlbumPage {
	albums := make([]music.SavedItem, 10)
	for i := range albums {
		n := offset + i
		albums[i] = music.SavedItem{ID: fmt.Sprintf("album-%d", n), Name: fmt.Sprintf("Cached album %d", n)}
	}
	return music.AlbumPage{ArtistURI: "artist-one", Albums: albums, Offset: offset, NextOffset: next, Complete: next < 0}
}
func newCooldownRetrieval(t *testing.T) (*driver, *cooldownRetrievalService) {
	t.Helper()
	s := &cooldownRetrievalService{cached: map[int]music.AlbumPage{0: cachedArtistPage(0, 10), 10: cachedArtistPage(10, 20), 20: cachedArtistPage(20, 30)}}
	s.collections = music.Collections{Artists: []music.SavedItem{{ID: "artist-one", Name: "Artist One"}}, Albums: []music.SavedItem{{ID: "album-one", Name: "Saved album"}}, ArtistState: "ready", AlbumState: "ready"}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	// Use a real session with this provider; the fixture owns all recorded reads.
	return retrievalSession(t, s), s
}
func TestCachedArtistPagesContinueWithoutHTTPDuringCooldown(t *testing.T) {
	d, s := newCooldownRetrieval(t)
	d.key("right")
	d.key("enter")
	d.has("Cached album 0")
	for range 8 {
		d.key("j")
	}
	for range 10 {
		d.pulse()
	}
	d.has("30 cached")
	s.mu.Lock()
	reads := append([]music.Query(nil), s.reads...)
	s.mu.Unlock()
	if len(reads) < 2 || reads[0].Offset != 0 || reads[1].Offset != 10 || reads[1].Policy != music.LocalOnly {
		t.Fatalf("cached expansion queries: %+v", reads)
	}
	if !strings.Contains(d.view(), "429") {
		t.Fatalf("cooldown not surfaced: %s", d.view())
	}
	retrievalMenu(d, 2)
	s.mu.Lock()
	reads = append([]music.Query(nil), s.reads...)
	s.mu.Unlock()
	forced := false
	for _, q := range reads {
		if q.Policy == music.Revalidate && q.Offset == 0 {
			forced = true
		}
	}
	if !forced {
		t.Fatalf("missing forced page zero: %+v", reads)
	}
	d.has("30 cached")
}
func TestFailedForcePageZeroKeepsLaterRowsAndMergesMissing(t *testing.T) {
	d, s := newCooldownRetrieval(t)
	d.key("right")
	d.key("enter")
	for range 8 {
		d.key("j")
	}
	for range 10 {
		d.pulse()
	}
	d.has("30 cached")
	s.mu.Lock()
	page := s.cached[0]
	page.Albums = append(page.Albums, music.SavedItem{ID: "extra-first-page", Name: "Extra cached album"})
	s.cached[0] = page
	s.mu.Unlock()
	retrievalMenu(d, 2)
	d.has("31 cached")
}
