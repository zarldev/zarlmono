package service_test

import (
	"errors"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
)

func TestBulkRefreshStopsAtGlobal429(t *testing.T) {
	testContext := t.Context()
	f := newServiceFixture(t)
	api := &catalogFixture429Access{}
	if err := f.EnableSavedLibrary(api); err != nil {
		t.Fatal(err)
	}
	_, err := f.RefreshArtistAlbums(testContext, catalogFixtureArtist)
	var h *libraryauth.HTTPError
	if !errors.As(err, &h) || h.Status != 429 {
		t.Fatalf("first refusal: %v", err)
	}
	_, err = f.RefreshArtistAlbums(testContext, catalogFixtureArtist)
	if !errors.As(err, &h) || h.Status != 429 {
		t.Fatalf("cooldown: %v", err)
	}
	calls := api.calls.Load()
	if calls != 1 {
		t.Fatalf("cooldown fetched: %d", calls)
	}
}
