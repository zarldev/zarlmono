package service_test

import (
	"testing"
	"time"
)

func TestStaleEmptySavedCollectionIsLoadingDuringRefresh(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	if err := f.EnableSavedLibrary(&catalogFixturePendingSavedLibrary{}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"artists", "albums"} {
		if err := f.store.PutSavedCatalog(ctx, "a", kind, nil, time.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	collections, err := f.SavedCollections(ctx)
	if err != nil || collections.ArtistState != "loading" || collections.AlbumState != "loading" {
		t.Fatalf("stale empty collections appeared authoritative: %+v %v", collections, err)
	}
}
