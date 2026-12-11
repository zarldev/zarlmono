package service_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

type searchAccess struct {
	mu     sync.Mutex
	calls  int
	search func(context.Context, string, string, int) (music.CatalogPage, error)
	closed bool
}

func (*searchAccess) DiscoverSaved(context.Context, string, string) ([]music.SavedItem, error) {
	return nil, nil
}
func (a *searchAccess) Close() error { a.mu.Lock(); defer a.mu.Unlock(); a.closed = true; return nil }
func (a *searchAccess) SearchCatalog(ctx context.Context, account, text string, offset int) (music.CatalogPage, error) {
	a.mu.Lock()
	a.calls++
	fn := a.search
	a.mu.Unlock()
	return fn(ctx, account, text, offset)
}
func (a *searchAccess) count() int { a.mu.Lock(); defer a.mu.Unlock(); return a.calls }
func searchGet(ctx context.Context, s *service.Service, text string, offset int, policy music.ReadPolicy) (music.Result, error) {
	return s.Get(ctx, music.COLLECTION, music.CatalogSearchID, music.Query{Search: text, Offset: offset, Parts: music.Metadata, Policy: policy})
}
func searchPage(t *testing.T, r music.Result) music.CatalogPage {
	t.Helper()
	p, ok := r.Value.(music.CatalogPage)
	if !ok {
		t.Fatalf("result type %T", r.Value)
	}
	return p
}

func TestCatalogSearchPublicPagesAreNotSaved(t *testing.T) {
	f := newServiceFixture(t)
	a := &searchAccess{search: func(_ context.Context, account, text string, offset int) (music.CatalogPage, error) {
		if account != "a" || text != "unowned album" {
			t.Errorf("provider arguments %q %q", account, text)
		}
		return music.CatalogPage{Artists: []music.CatalogItem{{Ref: music.Ref{Kind: music.ARTIST, ID: catalogFixtureArtist}, Name: "unowned artist", Artists: []music.Artist{{Name: "credit"}}}}, Albums: []music.CatalogItem{{Ref: music.Ref{Kind: music.ALBUM, ID: externalAlbum}, Name: "unowned album", Artists: []music.Artist{{Name: "credit"}}}}, Tracks: []music.Track{{URI: "spotify:track:0123456789ABCDEFGHIJKL", Title: "unowned track", Artists: []music.Artist{{Name: "credit"}}}}, Offset: offset, NextOffset: offset + 10}, nil
	}}
	if err := f.EnableSavedLibrary(a); err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int{0, 10} {
		r, err := searchGet(t.Context(), f.Service, " unowned album ", offset, music.PreferLocal)
		if err != nil {
			t.Fatal(err)
		}
		p := searchPage(t, r)
		if p.Offset != offset || p.NextOffset != offset+10 || len(p.Artists) != 1 || len(p.Albums) != 1 || len(p.Tracks) != 1 || p.Artists[0].Name != "unowned artist" || p.Albums[0].Name != "unowned album" || p.Tracks[0].Title != "unowned track" || r.State.Layer != music.Provider {
			t.Fatalf("offset %d: %+v", offset, r)
		}
	}
	if a.count() != 2 {
		t.Fatalf("pagination calls=%d", a.count())
	}
	saved, err := f.SavedCollections(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Artists) != 0 || len(saved.Albums) != 0 {
		t.Fatalf("catalog hits mutated saved membership: %+v", saved)
	}
	local, err := f.Get(t.Context(), music.COLLECTION, "search", music.Query{Search: "unowned", Parts: music.Metadata, Policy: music.LocalOnly})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := local.Value.(music.CollectionDetails); !ok {
		t.Fatalf("local search became %T", local.Value)
	}
	if a.count() != 2 {
		t.Fatal("local search called catalog provider")
	}
}

func TestCatalogSearchValidationAndIdentity(t *testing.T) {
	f := newServiceFixture(t)
	a := &searchAccess{search: func(context.Context, string, string, int) (music.CatalogPage, error) { return music.CatalogPage{}, nil }}
	if err := f.EnableSavedLibrary(a); err != nil {
		t.Fatal(err)
	}
	for _, q := range []music.Query{{Search: " ", Parts: music.Metadata}, {Search: "x\ny", Parts: music.Metadata}, {Search: strings.Repeat("x", 513), Parts: music.Metadata}, {Search: "x", Offset: 1, Parts: music.Metadata}, {Search: "x", Parts: music.Tracks}, {Search: "x", Parts: music.Metadata, Policy: music.ReadPolicy(255)}} {
		_, err := f.Get(t.Context(), music.COLLECTION, music.CatalogSearchID, q)
		if !errors.Is(err, music.ErrCatalogQueryInvalid) {
			t.Fatalf("query %+v: %v", q, err)
		}
	}
	if a.count() != 0 {
		t.Fatal("invalid queries reached provider")
	}
	if _, err := searchGet(t.Context(), f.Service, "missing", 0, music.LocalOnly); !errors.Is(err, library.ErrNotFound) {
		t.Fatalf("uncached local-only: %v", err)
	}
	f.engine.mu.Lock()
	f.engine.state.Account = "other"
	f.engine.mu.Unlock()
	if _, err := searchGet(t.Context(), f.Service, "x", 0, music.PreferLocal); !errors.Is(err, service.ErrLibraryNotConnected) {
		t.Fatalf("mismatched account: %v", err)
	}
	if a.count() != 0 {
		t.Fatal("mismatched account reached provider")
	}
}

func TestCatalogSearchMemoClonesAndRevalidate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newServiceFixture(t)
		a := &searchAccess{search: func(context.Context, string, string, int) (music.CatalogPage, error) {
			return music.CatalogPage{Artists: []music.CatalogItem{{Name: "original", Artists: []music.Artist{{Name: "credit"}}}}, Albums: []music.CatalogItem{{Name: "album", Artists: []music.Artist{{Name: "credit"}}}}, Tracks: []music.Track{{Title: "song", Artists: []music.Artist{{Name: "credit"}}}}}, nil
		}}
		if err := f.EnableSavedLibrary(a); err != nil {
			t.Fatal(err)
		}
		first, err := searchGet(t.Context(), f.Service, "alias", 0, music.PreferLocal)
		if err != nil {
			t.Fatal(err)
		}
		p := searchPage(t, first)
		p.Artists[0].Name = "mutated"
		p.Artists[0].Artists[0].Name = "mutated"
		p.Albums[0].Artists[0].Name = "mutated"
		p.Tracks[0].Artists[0].Name = "mutated"
		cached, err := searchGet(t.Context(), f.Service, "alias", 0, music.LocalOnly)
		if err != nil {
			t.Fatal(err)
		}
		p = searchPage(t, cached)
		if p.Artists[0].Name != "original" || p.Artists[0].Artists[0].Name != "credit" || p.Albums[0].Artists[0].Name != "credit" || p.Tracks[0].Artists[0].Name != "credit" || cached.State.Layer != music.Memory || a.count() != 1 {
			t.Fatalf("memo alias or layer: %+v calls=%d", cached, a.count())
		}
		time.Sleep(time.Minute + time.Nanosecond)
		stale, err := searchGet(t.Context(), f.Service, "alias", 0, music.LocalOnly)
		if err != nil || stale.State.State != music.Stale || a.count() != 1 {
			t.Fatalf("expired local: %+v %v calls=%d", stale, err, a.count())
		}
		fresh, err := searchGet(t.Context(), f.Service, "alias", 0, music.PreferLocal)
		if err != nil || fresh.State.State != music.Ready || a.count() != 2 {
			t.Fatalf("expired refresh: %+v %v calls=%d", fresh, err, a.count())
		}
		_, err = searchGet(t.Context(), f.Service, "alias", 0, music.Revalidate)
		if err != nil || a.count() != 3 {
			t.Fatalf("revalidate: %v calls=%d", err, a.count())
		}
	})
}

func TestCatalogSearchSharedCooldownAcrossQueries(t *testing.T) {
	f := newServiceFixture(t)
	a := &searchAccess{search: func(context.Context, string, string, int) (music.CatalogPage, error) {
		return music.CatalogPage{}, &music.ProviderHTTPError{Status: 429, RetryAfter: time.Minute, RetryAfterPresent: true}
	}}
	if err := f.EnableSavedLibrary(a); err != nil {
		t.Fatal(err)
	}
	_, err := searchGet(t.Context(), f.Service, "first", 0, music.PreferLocal)
	var httpErr *music.ProviderHTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != 429 {
		t.Fatalf("first 429: %v", err)
	}
	_, err = searchGet(t.Context(), f.Service, "second", 0, music.PreferLocal)
	if !errors.As(err, &httpErr) || httpErr.Status != 429 || a.count() != 1 {
		t.Fatalf("shared gate: %v calls=%d", err, a.count())
	}
}

func TestCatalogSearchCancelJoinAndClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newServiceFixture(t)
		started := make(chan struct{})
		returned := make(chan struct{})
		a := &searchAccess{search: func(ctx context.Context, _, _ string, _ int) (music.CatalogPage, error) {
			close(started)
			<-ctx.Done()
			close(returned)
			return music.CatalogPage{}, ctx.Err()
		}}
		if err := f.EnableSavedLibrary(a); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		result := make(chan error, 1)
		go func() { _, err := searchGet(ctx, f.Service, "shared", 0, music.PreferLocal); result <- err }()
		<-started
		joined := make(chan error, 1)
		joinCtx := t.Context()
		go func() { _, err := searchGet(joinCtx, f.Service, "shared", 0, music.PreferLocal); joined <- err }()
		synctest.Wait()
		cancel()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled caller: %v", err)
		}
		if a.count() != 1 {
			t.Fatalf("join made %d calls", a.count())
		}
		closed := make(chan error, 1)
		go func() { closed <- f.Close() }()
		if err := <-closed; err != nil {
			t.Fatal(err)
		}
		<-returned
		if err := <-joined; err == nil {
			t.Fatal("joined read succeeded after close")
		}
		a.mu.Lock()
		wasClosed := a.closed
		a.mu.Unlock()
		if !wasClosed {
			t.Fatal("provider not closed")
		}
	})
}

func TestCatalogSearchRejectsStaleAccountCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newServiceFixture(t)
		started, release := make(chan struct{}), make(chan struct{})
		a := &searchAccess{search: func(ctx context.Context, _, _ string, _ int) (music.CatalogPage, error) {
			close(started)
			select {
			case <-release:
				return music.CatalogPage{Tracks: []music.Track{{Title: "old account"}}}, nil
			case <-ctx.Done():
				return music.CatalogPage{}, ctx.Err()
			}
		}}
		if err := f.EnableSavedLibrary(a); err != nil {
			t.Fatal(err)
		}
		result := make(chan error, 1)
		ctx := t.Context() // Capture testing context before launching a goroutine.
		go func() { _, err := searchGet(ctx, f.Service, "stale", 0, music.PreferLocal); result <- err }()
		<-started
		f.engine.mu.Lock()
		f.engine.state.Account = "other"
		f.engine.mu.Unlock()
		close(release)
		if err := <-result; !errors.Is(err, service.ErrLibraryNotConnected) {
			t.Fatalf("stale completion: %v", err)
		}
		f.engine.mu.Lock()
		f.engine.state.Account = "a"
		f.engine.mu.Unlock()
		if _, err := searchGet(ctx, f.Service, "stale", 0, music.LocalOnly); !errors.Is(err, library.ErrNotFound) {
			t.Fatalf("stale result entered memo: %v", err)
		}
	})
}
