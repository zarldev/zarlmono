package service_test

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

type pageAccessFake struct {
	fakeLibraryAccess
	mu      sync.Mutex
	calls   []int
	failure error
	started chan struct{}
	release chan struct{}
	pages   map[int]music.AlbumPage
}

func (a *pageAccessFake) DiscoverArtistAlbumPage(ctx context.Context, account, artist string, offset int) (music.AlbumPage, error) {
	a.mu.Lock()
	a.calls = append(a.calls, offset)
	failure, started, release := a.failure, a.started, a.release
	response, scripted := a.pages[offset]
	a.mu.Unlock()
	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if release != nil {
		select {
		case <-release:
		case <-ctx.Done():
			return music.AlbumPage{}, ctx.Err()
		}
	}
	if failure != nil {
		return music.AlbumPage{}, failure
	}
	if scripted {
		response.Scope = artistReleasesScope
		return response, nil
	}
	return music.AlbumPage{ArtistURI: artist, Scope: artistReleasesScope, Offset: offset, NextOffset: offset + 10, Albums: []music.SavedItem{{ID: "album", ArtistIDs: []string{artist}}}}, nil
}
func (a *pageAccessFake) count() int { a.mu.Lock(); defer a.mu.Unlock(); return len(a.calls) }

func TestArtistAlbumPageDemandRestartAndLegacy(t *testing.T) {
	testContext := t.Context()
	ctx := testContext
	path := filepath.Join(t.TempDir(), "db")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	access := &pageAccessFake{}
	s := New(ctx, store, &fakeEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
	if err = s.EnableSavedLibrary(access); err != nil {
		t.Fatal(err)
	}
	first, err := s.ArtistAlbumPage(ctx, discographyArtist, 0, false)
	if err != nil || first.NextOffset != 10 || access.count() != 1 {
		t.Fatalf("first: %+v %v calls=%d", first, err, access.count())
	}
	first.Albums[0].ArtistIDs[0] = "mutated"
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	access = &pageAccessFake{}
	s = New(ctx, store, &fakeEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
	defer s.Close()
	if err = s.EnableSavedLibrary(access); err != nil {
		t.Fatal(err)
	}
	first, err = s.ArtistAlbumPage(ctx, discographyArtist, 0, false)
	if err != nil || access.count() != 0 || first.Albums[0].ArtistIDs[0] != discographyArtist {
		t.Fatalf("durable: %+v %v calls=%d", first, err, access.count())
	}
	if _, err = s.ArtistAlbumPage(ctx, discographyArtist, 10, false); err != nil || access.count() != 1 {
		t.Fatalf("next explicit: %v calls=%d", err, access.count())
	}
	other := "spotify:artist:1111111111111111111111"
	if err = store.PutArtistCatalog(ctx, "a", other, []music.SavedItem{{ID: "legacy", ArtistIDs: []string{other}}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	page, err := s.ArtistAlbumPage(ctx, other, 0, false)
	if err != nil || !page.Complete || page.Albums[0].ID != "legacy" || access.count() != 1 {
		t.Fatalf("legacy: %+v %v calls=%d", page, err, access.count())
	}
}

func TestArtistAlbumPageCoalesceAndCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		testContext := t.Context()
		ctx := testContext
		store, err := library.Open(filepath.Join(t.TempDir(), "db"))
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		access := &pageAccessFake{started: make(chan struct{}, 1), release: make(chan struct{})}
		s := New(ctx, store, &fakeEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
		defer s.Close()
		if err = s.EnableSavedLibrary(access); err != nil {
			t.Fatal(err)
		}
		results := make(chan error, 2)
		go func() { _, e := s.ArtistAlbumPage(ctx, discographyArtist, 0, false); results <- e }()
		<-access.started
		go func() { _, e := s.ArtistAlbumPage(ctx, discographyArtist, 0, false); results <- e }()
		synctest.Wait()
		close(access.release)
		for range 2 {
			if err := <-results; err != nil {
				t.Fatal(err)
			}
		}
		if access.count() != 1 {
			t.Fatalf("duplicate fetch: %d", access.count())
		}
		access.mu.Lock()
		access.failure = &libraryauth.HTTPError{Status: 429, RetryAfter: time.Hour}
		access.mu.Unlock()
		page, err := s.ArtistAlbumPage(ctx, discographyArtist, 0, true)
		var httpErr *libraryauth.HTTPError
		if !errors.As(err, &httpErr) || page.Albums[0].ID != "album" {
			t.Fatalf("refresh fallback: %+v %v", page, err)
		}
		got, getErr := s.Get(ctx, music.ARTIST, discographyArtist, music.Query{Policy: music.Revalidate, Parts: music.Metadata | music.ArtistAlbumsPart})
		v, valid := got.Value.(music.ArtistDetails)
		if getErr != nil || !valid || v.Albums.Albums[0].ID != "album" || got.State.RefreshProblem == nil || got.State.RefreshProblem.HTTPStatus != 429 {
			t.Fatalf("Get must retain cached value and typed problem: %+v %v", got, getErr)
		}
		if httpErr.RetryAt.IsZero() || httpErr.RetryAfter < 0 || httpErr.Status != got.State.RefreshProblem.HTTPStatus {
			t.Fatalf("legacy HTTP metadata: %+v / %+v", httpErr, got.State.RefreshProblem)
		}
		count := access.count()
		_, err = s.ArtistAlbumPage(ctx, "spotify:artist:1111111111111111111111", 0, true)
		if !errors.As(err, &httpErr) || access.count() != count {
			t.Fatalf("shared cooldown: %v calls=%d", err, access.count())
		}
		stored, ok, err := store.GetArtistPage(ctx, "a", discographyArtist, 0)
		if err != nil || !ok || stored.Albums[0].ID != "album" {
			t.Fatalf("persisted fallback: %+v %v %v", stored, ok, err)
		}
	})
}

func TestArtistAlbumPageLaterFailureAndClose(t *testing.T) {
	testContext := t.Context()
	ctx := testContext
	store, err := library.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	access := &pageAccessFake{}
	s := New(ctx, store, &fakeEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
	if err = s.EnableSavedLibrary(access); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ArtistAlbumPage(ctx, discographyArtist, 0, false); err != nil {
		t.Fatal(err)
	}
	access.mu.Lock()
	access.failure = &libraryauth.HTTPError{Status: 503}
	access.mu.Unlock()
	if _, err = s.ArtistAlbumPage(ctx, discographyArtist, 10, false); err == nil {
		t.Fatal("page 1 failure hidden")
	}
	page, ok, err := store.GetArtistPage(ctx, "a", discographyArtist, 0)
	if err != nil || !ok || page.Albums[0].ID != "album" {
		t.Fatalf("page 0 lost: %+v %v %v", page, ok, err)
	}
	if _, ok, err = store.GetArtistPage(ctx, "a", discographyArtist, 10); err != nil || ok {
		t.Fatalf("failed page cached: %v %v", ok, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ArtistAlbumPage(ctx, discographyArtist, 0, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("closed read: %v", err)
	}
}

func TestArtistAlbumPageCanceledWaiterStopsWorker(t *testing.T) {
	testContext := t.Context()
	store, err := library.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	access := &pageAccessFake{started: make(chan struct{}, 1), release: make(chan struct{})}
	s := New(testContext, store, &fakeEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
	if err = s.EnableSavedLibrary(access); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(testContext)
	result := make(chan error, 1)
	go func() { _, e := s.ArtistAlbumPage(ctx, discographyArtist, 0, false); result <- e }()
	<-access.started
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter: %v", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.GetArtistPage(testContext, "a", discographyArtist, 0); err != nil || ok {
		t.Fatalf("canceled worker published: %v %v", ok, err)
	}
	_, _, found, err := store.RequestState(testContext, "a", "spotify-library:artist-albums", discographyArtist)
	if err != nil || found {
		t.Fatalf("cancellation cooldown: %v %v", found, err)
	}
}

func TestArtistAlbumPageIdentityChangesDuringFlight(t *testing.T) {
	testContext := t.Context()
	store, err := library.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	engine := &fakeEngine{state: music.Playback{Ready: true, Account: "a"}}
	access := &pageAccessFake{started: make(chan struct{}, 1), release: make(chan struct{})}
	s := New(testContext, store, engine, t.TempDir(), "a")
	defer s.Close()
	if err := s.EnableSavedLibrary(access); err != nil {
		t.Fatal(err)
	}
	type result struct {
		page music.AlbumPage
		err  error
	}
	results := make(chan result, 1)
	go func() {
		p, e := s.ArtistAlbumPage(testContext, discographyArtist, 0, false)
		results <- result{p, e}
	}()
	<-access.started
	engine.mu.Lock()
	engine.state = music.Playback{Ready: true, Account: "b"}
	engine.mu.Unlock()
	close(access.release)
	got := <-results
	if !errors.Is(got.err, ErrLibraryNotConnected) || len(got.page.Albums) != 0 {
		t.Fatalf("changed identity: %+v %v", got.page, got.err)
	}
}

func TestArtistAlbumPageOfflineIdentityAndNewestCache(t *testing.T) {
	testContext := t.Context()
	ctx := testContext
	store, err := library.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	engine := &fakeEngine{state: music.Playback{Account: "a"}}
	access := &pageAccessFake{}
	s := New(ctx, store, engine, t.TempDir(), "a")
	defer s.Close()
	if err := s.EnableSavedLibrary(access); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := store.PutArtistCatalog(ctx, "a", discographyArtist, []music.SavedItem{{ID: "old", ArtistIDs: []string{discographyArtist}}}, old); err != nil {
		t.Fatal(err)
	}
	offlineArtist := "spotify:artist:2222222222222222222222"
	if err := store.PutArtistPage(ctx, "a", music.AlbumPage{ArtistURI: offlineArtist, Scope: artistReleasesScope, Offset: 0, Complete: true, NextOffset: -1, CheckedAt: time.Now(), Albums: []music.SavedItem{{ID: "local", ArtistIDs: []string{offlineArtist}}}}); err != nil {
		t.Fatal(err)
	}
	local, localErr := s.ArtistAlbumPage(ctx, offlineArtist, 0, false)
	if localErr != nil || len(local.Albums) != 1 || local.Albums[0].ID != "local" || access.count() != 0 {
		t.Fatalf("offline page: %+v %v", local, localErr)
	}
	miss, missErr := s.ArtistAlbumPage(ctx, "spotify:artist:1111111111111111111111", 0, false)
	if !errors.Is(missErr, ErrLibraryNotConnected) || len(miss.Albums) != 0 || access.count() != 0 {
		t.Fatalf("offline cold miss: %+v %v", miss, missErr)
	}
	page, err := s.ArtistAlbumPage(ctx, discographyArtist, 0, false)
	if err != nil || page.Albums[0].ID != "old" || access.count() != 0 {
		t.Fatalf("offline full: %+v %v calls=%d", page, err, access.count())
	}
	if err := store.PutArtistPage(ctx, "a", music.AlbumPage{ArtistURI: discographyArtist, Scope: artistReleasesScope, Offset: 0, Complete: true, NextOffset: -1, CheckedAt: time.Now(), Albums: []music.SavedItem{{ID: "new", ArtistIDs: []string{discographyArtist}}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutArtistCatalog(ctx, "a", discographyArtist, []music.SavedItem{{ID: "full"}}, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	page, err = s.ArtistAlbumPage(ctx, discographyArtist, 0, false)
	if err != nil || page.Albums[0].ID != "new" || access.count() != 0 {
		t.Fatalf("newest page: %+v %v", page, err)
	}
	page.Albums[0].ArtistIDs[0] = "changed"
	page, err = s.ArtistAlbumPage(ctx, discographyArtist, 0, false)
	if err != nil || page.Albums[0].ArtistIDs[0] != discographyArtist {
		t.Fatalf("copy: %+v %v", page, err)
	}
	engine.mu.Lock()
	engine.state = music.Playback{Ready: true, Account: "b"}
	engine.mu.Unlock()
	page, err = s.ArtistAlbumPage(ctx, discographyArtist, 0, false)
	if !errors.Is(err, ErrLibraryNotConnected) || len(page.Albums) != 0 {
		t.Fatalf("identity leak: %+v %v", page, err)
	}
}

func TestArtistAlbumPageStaleFullFailureAndCorruptPage(t *testing.T) {
	testContext := t.Context()
	ctx := testContext
	store, err := library.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	access := &pageAccessFake{failure: &libraryauth.HTTPError{Status: 429, RetryAfter: time.Minute}}
	s := New(ctx, store, &fakeEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
	defer s.Close()
	if err := s.EnableSavedLibrary(access); err != nil {
		t.Fatal(err)
	}
	if err := store.PutArtistCatalog(ctx, "a", discographyArtist, []music.SavedItem{{ID: "fallback", ArtistIDs: []string{discographyArtist}}}, time.Now().Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	page, err := s.ArtistAlbumPage(ctx, discographyArtist, 0, false)
	var httpErr *libraryauth.HTTPError
	if !errors.As(err, &httpErr) || page.Albums[0].ID != "fallback" {
		t.Fatalf("stale fallback: %+v %v", page, err)
	}
}

func TestArtistAlbumPageRefreshEpochAcrossRestart(t *testing.T) {
	testContext := t.Context()
	ctx := testContext
	path := filepath.Join(t.TempDir(), "db")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Minute)
	items := make([]music.SavedItem, 24)
	for i := range items {
		items[i].ID = "old-" + strconv.Itoa(i)
		items[i].ArtistIDs = []string{discographyArtist}
	}
	if err := store.PutArtistCatalog(ctx, "a", discographyArtist, items, old); err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int{0, 10, 20} {
		stamp := old
		if offset > 0 {
			stamp = old.Add(time.Second)
		}
		if err := store.PutArtistPage(ctx, "a", music.AlbumPage{ArtistURI: discographyArtist, Scope: artistReleasesScope, Offset: offset, NextOffset: offset + 10, CheckedAt: stamp, Albums: []music.SavedItem{{ID: "old-page", ArtistIDs: []string{discographyArtist}}}}); err != nil {
			t.Fatal(err)
		}
	}
	access := &pageAccessFake{pages: map[int]music.AlbumPage{
		0:  {ArtistURI: discographyArtist, Offset: 0, NextOffset: 10, Albums: []music.SavedItem{{ID: "inserted", ArtistIDs: []string{discographyArtist}}}},
		10: {ArtistURI: discographyArtist, Offset: 10, NextOffset: 20, Albums: []music.SavedItem{{ID: "shifted", ArtistIDs: []string{discographyArtist}}}},
		20: {ArtistURI: discographyArtist, Offset: 20, Complete: true, NextOffset: -1, Albums: []music.SavedItem{{ID: "tail", ArtistIDs: []string{discographyArtist}}}},
	}}
	makeService := func(st *library.Store, api *pageAccessFake) *service.Service {
		s := New(ctx, st, &fakeEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
		if err := s.EnableSavedLibrary(api); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := makeService(store, access)
	page, err := s.ArtistAlbumPage(ctx, discographyArtist, 0, true)
	if err != nil || page.Albums[0].ID != "inserted" || page.Complete {
		t.Fatalf("new zero: %+v %v", page, err)
	}
	access.mu.Lock()
	access.failure = errors.New("transient")
	access.mu.Unlock()
	page, err = s.ArtistAlbumPage(ctx, discographyArtist, 10, false)
	if err == nil || page.Albums[0].ID != "old-page" || access.count() != 2 {
		t.Fatalf("stale page fallback: %+v %v calls=%d", page, err, access.count())
	}
	access.mu.Lock()
	access.failure = nil
	access.mu.Unlock()
	page, err = s.ArtistAlbumPage(ctx, discographyArtist, 10, false)
	if err != nil || page.Albums[0].ID != "shifted" || page.Complete || access.count() != 3 {
		t.Fatalf("new page one: %+v %v calls=%d", page, err, access.count())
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
	access = &pageAccessFake{pages: access.pages}
	s = makeService(store, access)
	defer s.Close()
	page, err = s.ArtistAlbumPage(ctx, discographyArtist, 20, false)
	if err != nil || page.Albums[0].ID != "tail" || !page.Complete || access.count() != 1 {
		t.Fatalf("restart page two: %+v %v calls=%d", page, err, access.count())
	}
	page, err = s.ArtistAlbumPage(ctx, discographyArtist, 10, false)
	if err != nil || page.Albums[0].ID != "shifted" || access.count() != 1 {
		t.Fatalf("page one retained: %+v %v calls=%d", page, err, access.count())
	}
}

func TestArtistAlbumPageFailedZeroDoesNotAdvanceEpoch(t *testing.T) {
	testContext := t.Context()
	ctx := testContext
	store, err := library.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	items := make([]music.SavedItem, 24)
	for i := range items {
		items[i].ID = "old-" + strconv.Itoa(i)
		items[i].ArtistIDs = []string{discographyArtist}
	}
	if err := store.PutArtistCatalog(ctx, "a", discographyArtist, items, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	access := &pageAccessFake{failure: &libraryauth.HTTPError{Status: 429, RetryAfter: time.Hour}}
	s := New(ctx, store, &fakeEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
	defer s.Close()
	if err := s.EnableSavedLibrary(access); err != nil {
		t.Fatal(err)
	}
	page, err := s.ArtistAlbumPage(ctx, discographyArtist, 0, true)
	if err == nil || page.Complete || page.NextOffset != 10 {
		t.Fatalf("failed refresh fallback: %+v %v", page, err)
	}
	epoch, err := store.ArtistPageEpoch(ctx, "a", discographyArtist)
	if err != nil || !epoch.IsZero() {
		t.Fatalf("failed epoch: %v %v", epoch, err)
	}
	page, err = s.ArtistAlbumPage(ctx, discographyArtist, 10, false)
	if err != nil || page.Albums[0].ID != "old-10" || access.count() != 1 {
		t.Fatalf("old catalog intact: %+v %v calls=%d", page, err, access.count())
	}
}

func TestArtistAlbumPageEmptyZeroTerminatesEpoch(t *testing.T) {
	testContext := t.Context()
	ctx := testContext
	store, err := library.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.PutArtistCatalog(ctx, "a", discographyArtist, []music.SavedItem{{ID: "old", ArtistIDs: []string{discographyArtist}}}, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	access := &pageAccessFake{pages: map[int]music.AlbumPage{0: {ArtistURI: discographyArtist, Offset: 0, NextOffset: -1, Complete: true}}}
	s := New(ctx, store, &fakeEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
	defer s.Close()
	if err := s.EnableSavedLibrary(access); err != nil {
		t.Fatal(err)
	}
	page, err := s.ArtistAlbumPage(ctx, discographyArtist, 0, true)
	if err != nil || !page.Complete || len(page.Albums) != 0 {
		t.Fatalf("empty terminal: %+v %v", page, err)
	}
	page, err = s.ArtistAlbumPage(ctx, discographyArtist, 0, false)
	if err != nil || !page.Complete || len(page.Albums) != 0 || access.count() != 1 {
		t.Fatalf("cached empty: %+v %v calls=%d", page, err, access.count())
	}
}
