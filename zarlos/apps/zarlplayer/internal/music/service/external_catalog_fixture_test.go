package service_test

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// catalogFixturePendingSavedLibrary keeps discovery in flight until service shutdown.
type catalogFixturePendingSavedLibrary struct{}

func (*catalogFixturePendingSavedLibrary) DiscoverSaved(ctx context.Context, _, _ string) ([]music.SavedItem, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (*catalogFixturePendingSavedLibrary) Close() error { return nil }

const catalogFixtureArtist = "spotify:artist:0123456789012345678901"

type catalogFixture429Access struct{ calls atomic.Int32 }

func (*catalogFixture429Access) DiscoverSaved(context.Context, string, string) ([]music.SavedItem, error) {
	return nil, nil
}

func (*catalogFixture429Access) Close() error { return nil }

func (a *catalogFixture429Access) DiscoverArtistAlbumPage(context.Context, string, string, int) (music.AlbumPage, error) {
	a.calls.Add(1)
	return music.AlbumPage{}, &libraryauth.HTTPError{Status: 429, RetryAfter: time.Minute}
}
