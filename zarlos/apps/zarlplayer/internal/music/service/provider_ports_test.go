package service_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// catalogFixtureReadOnlyLibrary has no authorization capability.
type catalogFixtureReadOnlyLibrary struct {
	mu     sync.Mutex
	calls  []string
	closed bool
}

var _ music.LibraryProvider = (*catalogFixtureReadOnlyLibrary)(nil)

func (p *catalogFixtureReadOnlyLibrary) DiscoverSaved(_ context.Context, account, kind string) ([]music.SavedItem, error) {
	p.mu.Lock()
	p.calls = append(p.calls, account+":"+kind)
	p.mu.Unlock()
	if kind == "artists" {
		return []music.SavedItem{{ID: "spotify:artist:0123456789012345678901", Name: "read only"}}, nil
	}
	return nil, nil
}

func (p *catalogFixtureReadOnlyLibrary) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	return nil
}

func TestReadOnlyLibraryProviderNeedsNoAuthorization(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	provider := &catalogFixtureReadOnlyLibrary{}
	if err := f.EnableSavedLibrary(provider); err != nil {
		t.Fatal(err)
	}
	if err := f.AuthorizeSavedLibrary(ctx, func(string) { t.Error("unexpected authorization URL") }); !errors.Is(err, music.ErrLibraryAuthorizationConfig) || !strings.Contains(err.Error(), "authorization not supported") {
		t.Fatalf("unsupported authorization: %v", err)
	}
	provider.mu.Lock()
	callsBefore := len(provider.calls)
	provider.mu.Unlock()
	if callsBefore != 0 {
		t.Fatalf("authorization triggered discovery: %d", callsBefore)
	}
	q := music.Query{Parts: music.Metadata | music.Tracks}
	if _, err := f.Get(ctx, music.COLLECTION, "saved", q); err != nil {
		t.Fatal(err)
	}
	var result music.Result
	deadline := time.After(3 * time.Second)
	for {
		var err error
		result, err = f.Get(ctx, music.COLLECTION, "saved", q)
		if err != nil {
			t.Fatal(err)
		}
		collections := result.Value.(music.CollectionDetails).Collections
		if collections.ArtistState == "ready" && collections.AlbumState == "empty" {
			break
		}
		if result.Updated == nil {
			t.Fatalf("missing update while discovery pending: %+v", collections)
		}
		select {
		case <-result.Updated:
		case <-deadline:
			t.Fatal("saved discovery did not complete")
		}
	}
	collections := result.Value.(music.CollectionDetails).Collections
	if len(collections.Artists) != 1 || collections.Artists[0].Name != "read only" || collections.ArtistState != "ready" || collections.AlbumState != "empty" {
		t.Fatalf("read-only collections: %+v", collections)
	}
	provider.mu.Lock()
	callsAfter := len(provider.calls)
	provider.mu.Unlock()
	if callsAfter != 2 {
		t.Fatalf("saved discovery calls: %d", callsAfter)
	}
	closeErr := f.Close()
	provider.mu.Lock()
	closed := provider.closed
	provider.mu.Unlock()
	if closeErr != nil || !closed {
		t.Fatalf("provider close: %v, closed=%v", closeErr, closed)
	}
}
