package service_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const discographyArtist = "spotify:artist:0123456789012345678901"

type discographyAccess struct {
	fakeLibraryAccess
	muAlbums   sync.Mutex
	calls      []string
	albums     []music.SavedItem
	albumErr   error
	failOffset int
	started    chan struct{}
	returned   chan struct{}
}

func (a *discographyAccess) DiscoverArtistAlbumPage(ctx context.Context, account, artist string, offset int) (music.AlbumPage, error) {
	a.muAlbums.Lock()
	a.calls = append(a.calls, account+":"+artist)
	items, err, started, returned := append([]music.SavedItem(nil), a.albums...), a.albumErr, a.started, a.returned
	a.muAlbums.Unlock()
	if a.failOffset > 0 && offset != a.failOffset {
		err = nil
	}
	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		if returned != nil {
			close(returned)
		}
		return music.AlbumPage{}, ctx.Err()
	}
	if err != nil {
		return music.AlbumPage{}, err
	}
	end := min(offset+10, len(items))
	if offset > len(items) {
		offset = len(items)
	}
	page := music.AlbumPage{ArtistURI: artist, Scope: artistReleasesScope, Offset: offset, Albums: items[offset:end], NextOffset: offset + 10}
	if end == len(items) {
		page.Complete = true
		page.NextOffset = -1
	}
	return page, nil
}

func TestArtistAlbumsValidationAndPageCapability(t *testing.T) {
	testContext := t.Context()
	s := newLibraryService(t, &fakeEngine{state: music.Playback{Ready: true, Account: "native"}})
	api := &discographyAccess{}
	if err := s.EnableSavedLibrary(api); err != nil {
		t.Fatal(err)
	}
	for _, uri := range []string{"", "spotify:album:0123456789012345678901", "spotify:artist:short"} {
		if _, err := s.ArtistAlbums(testContext, uri); !errors.Is(err, libraryauth.ErrConfig) {
			t.Fatalf("%q: %v", uri, err)
		}
	}
	if _, err := s.ArtistAlbums(testContext, discographyArtist); err != nil {
		t.Fatal(err)
	}
	api.muAlbums.Lock()
	calls := len(api.calls)
	api.muAlbums.Unlock()
	if calls != 1 {
		t.Fatalf("page calls = %d", calls)
	}
	s2 := newLibraryService(t, &fakeEngine{state: music.Playback{Ready: true, Account: "native"}})
	if err := s2.EnableSavedLibrary(&fakeLibraryAccess{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.ArtistAlbums(testContext, discographyArtist); !errors.Is(err, ErrSavedLibraryUnavailable) {
		t.Fatalf("no page capability: %v", err)
	}
}

func TestArtistAlbumsBulkAndPartialError(t *testing.T) {
	testContext := t.Context()
	s := newLibraryService(t, &fakeEngine{state: music.Playback{Ready: true, Account: "native"}})
	albums := make([]music.SavedItem, 13)
	for i := range albums {
		albums[i].ID = "spotify:album:0123456789012345678901" + string(rune('a'+i))
		albums[i].ArtistIDs = []string{discographyArtist}
	}
	api := &discographyAccess{albums: albums}
	if err := s.EnableSavedLibrary(api); err != nil {
		t.Fatal(err)
	}
	got, err := s.ArtistAlbums(testContext, discographyArtist)
	if err != nil || !reflect.DeepEqual(got, albums) {
		t.Fatalf("bulk: %v %v", got, err)
	}
	api.muAlbums.Lock()
	calls := len(api.calls)
	api.muAlbums.Unlock()
	if calls != 2 {
		t.Fatalf("pages: %d", calls)
	}
}

func TestArtistAlbumsKeepsPartialOnLater429(t *testing.T) {
	testContext := t.Context()
	s := newLibraryService(t, &fakeEngine{state: music.Playback{Ready: true, Account: "native"}})
	albums := make([]music.SavedItem, 11)
	for i := range albums {
		albums[i].ID = string(rune('a' + i))
		albums[i].ArtistIDs = []string{discographyArtist}
	}
	api := &discographyAccess{albums: albums, failOffset: 10, albumErr: &libraryauth.HTTPError{Status: 429, RetryAfter: time.Minute}}
	if err := s.EnableSavedLibrary(api); err != nil {
		t.Fatal(err)
	}
	got, err := s.ArtistAlbums(testContext, discographyArtist)
	var httpErr *libraryauth.HTTPError
	if len(got) != 10 || !errors.As(err, &httpErr) || httpErr.Status != 429 {
		t.Fatalf("partial: %v %v", got, err)
	}
	api.muAlbums.Lock()
	calls := len(api.calls)
	api.muAlbums.Unlock()
	if calls != 2 {
		t.Fatalf("pages: %d", calls)
	}
}

func TestArtistAlbumsCloseCancelsPage(t *testing.T) {
	testContext := t.Context()
	s := newLibraryService(t, &fakeEngine{state: music.Playback{Ready: true, Account: "native"}})
	api := &discographyAccess{started: make(chan struct{}, 1), returned: make(chan struct{})}
	if err := s.EnableSavedLibrary(api); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { _, err := s.ArtistAlbums(testContext, discographyArtist); result <- err }()
	select {
	case <-api.started:
	case <-time.After(3 * time.Second):
		t.Fatal("page did not start")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-api.returned:
	default:
		t.Fatal("Close did not join page")
	}
	if err := <-result; !errors.Is(err, context.Canceled) && !errors.Is(err, ErrLibraryNotConnected) {
		t.Fatalf("cancel: %v", err)
	}
}
