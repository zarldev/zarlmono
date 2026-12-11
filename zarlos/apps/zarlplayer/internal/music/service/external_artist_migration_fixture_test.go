package service_test

import (
	"context"
	"sync"

	"path/filepath"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

const choiceTrack = "spotify:track:0123456789abcdefghijkl"
const choiceArtist = "spotify:artist:0123456789abcdefghijkl"

type artistMigrationEngine struct {
	fixtureEngine
	muChoice sync.Mutex
	calls    int
	gotURI   string
	response music.Track
	await    <-chan struct{}
	entered  chan<- struct{}
}

func (e *artistMigrationEngine) FetchTrackMetadata(ctx context.Context, uris []string) ([]music.Track, error) {
	e.muChoice.Lock()
	e.calls++
	e.gotURI = uris[0]
	response, entered, await := e.response, e.entered, e.await
	e.muChoice.Unlock()
	if entered != nil {
		entered <- struct{}{}
	}
	if await != nil {
		select {
		case <-await:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return []music.Track{response}, nil
}

func (e *artistMigrationEngine) choiceSnapshot() (int, string) {
	e.muChoice.Lock()
	defer e.muChoice.Unlock()
	return e.calls, e.gotURI
}

func setArtistMigrationState(e *artistMigrationEngine, state music.Playback) {
	e.mu.Lock()
	e.state = state
	e.mu.Unlock()
}

const artistMigrationScope = "artist-releases-v1"
const artistMigrationURI = "spotify:artist:0123456789012345678901"

// Shared public-boundary fixtures for the migrated artist suites.
const artistReleasesScope = artistMigrationScope
const legacyArtistFallbackScope = "legacy-artist-releases-fallback"

type fakeEngine = fixtureEngine
type fakeLibraryAccess = catalogFixturePendingSavedLibrary

var New = service.New
var ErrLibraryNotConnected = service.ErrLibraryNotConnected
var ErrSavedLibraryUnavailable = service.ErrSavedLibraryUnavailable

func newLibraryService(t *testing.T, engine *fixtureEngine) *service.Service {
	t.Helper()
	store, err := library.Open(filepath.Join(t.TempDir(), "saved.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	s := service.New(t.Context(), store, engine, t.TempDir(), "native")
	t.Cleanup(func() { _ = s.Close() })
	return s
}

type artistMigrationPageAccess struct {
	mu         sync.Mutex
	calls      int
	failure    error
	started    chan struct{}
	release    <-chan struct{}
	pages      map[int]music.AlbumPage
	albums     []music.SavedItem
	failOffset int
	returned   chan struct{}
}

func (*artistMigrationPageAccess) DiscoverSaved(context.Context, string, string) ([]music.SavedItem, error) {
	return nil, nil
}
func (*artistMigrationPageAccess) Close() error { return nil }
func (a *artistMigrationPageAccess) DiscoverArtistAlbumPage(ctx context.Context, _, artist string, offset int) (music.AlbumPage, error) {
	a.mu.Lock()
	a.calls++
	failure, started, release := a.failure, a.started, a.release
	response, scripted := a.pages[offset]
	items, failOffset, returned := append([]music.SavedItem(nil), a.albums...), a.failOffset, a.returned
	a.mu.Unlock()
	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
		if returned != nil {
			<-ctx.Done()
			close(returned)
			return music.AlbumPage{}, ctx.Err()
		}
	}
	if release != nil {
		select {
		case <-release:
		case <-ctx.Done():
			return music.AlbumPage{}, ctx.Err()
		}
	}
	if failOffset > 0 && offset != failOffset {
		failure = nil
	}
	if failure != nil {
		return music.AlbumPage{}, failure
	}
	if scripted {
		response.Scope = artistMigrationScope
		return response, nil
	}
	if items != nil {
		if offset > len(items) {
			offset = len(items)
		}
		end := min(offset+10, len(items))
		page := music.AlbumPage{ArtistURI: artist, Scope: artistMigrationScope, Offset: offset, Albums: items[offset:end], NextOffset: offset + 10}
		if end == len(items) {
			page.Complete = true
			page.NextOffset = -1
		}
		return page, nil
	}
	return music.AlbumPage{ArtistURI: artist, Scope: artistMigrationScope, Offset: offset, NextOffset: offset + 10, Albums: []music.SavedItem{{ID: "album", ArtistIDs: []string{artist}}}}, nil
}
func (a *artistMigrationPageAccess) count() int     { a.mu.Lock(); defer a.mu.Unlock(); return a.calls }
func (a *artistMigrationPageAccess) fail(err error) { a.mu.Lock(); a.failure = err; a.mu.Unlock() }
