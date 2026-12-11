package library_test

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSavedImagesRoundTripAndIsolation(t *testing.T) {
	s, err := library.Open(filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	at := time.Date(2025, 2, 3, 4, 5, 6, 7, time.UTC)
	items := []music.SavedItem{
		{ID: "spotify:album:B", Name: "B", Artist: "Act", ArtistIDs: []string{"spotify:artist:X"}, AddedAt: at, ImageURL: "https://i.scdn.co/image/B"},
		{ID: "spotify:album:A", Name: "A"},
	}
	if err := s.PutSavedCatalog(ctx, "one", "albums", items, at); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSavedCatalog(ctx, "two", "albums", []music.SavedItem{{ID: "spotify:album:B", Name: "Other", ImageURL: "https://mosaic.scdn.co/image/other"}}, at); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSavedCatalog(ctx, "one", "artists", []music.SavedItem{{ID: "spotify:artist:X", Name: "Act", ImageURL: "https://spotifycdn.com/act"}}, at); err != nil {
		t.Fatal(err)
	}
	got, checked, err := s.SavedCatalog(ctx, "one", "albums")
	if err != nil || !checked.Equal(at) || !reflect.DeepEqual(got, items) {
		t.Fatalf("albums %#v %v %v", got, checked, err)
	}
	other, _, err := s.SavedCatalog(ctx, "two", "albums")
	if err != nil || len(other) != 1 || other[0].ImageURL != "https://mosaic.scdn.co/image/other" {
		t.Fatalf("other %#v %v", other, err)
	}
	artists, _, err := s.SavedCatalog(ctx, "one", "artists")
	if err != nil || len(artists) != 1 || artists[0].ImageURL != "https://spotifycdn.com/act" {
		t.Fatalf("artists %#v %v", artists, err)
	}
}

func TestSavedImagesLegacyMigrationConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range []string{
		`CREATE TABLE saved_items (account TEXT NOT NULL, kind TEXT NOT NULL, id TEXT NOT NULL, name TEXT NOT NULL, artist TEXT NOT NULL, artist_ids TEXT NOT NULL, added_at INTEGER NOT NULL, position INTEGER NOT NULL, PRIMARY KEY(account,kind,id))`,
		`CREATE TABLE saved_state (account TEXT NOT NULL, kind TEXT NOT NULL, checked_at INTEGER NOT NULL, PRIMARY KEY(account,kind))`,
		`INSERT INTO saved_items VALUES ('one','albums','B','Bee','Act','["spotify:artist:X"]',123,1),('one','albums','A','Aye','','null',0,0)`,
		`INSERT INTO saved_state VALUES ('one','albums',456)`,
	} {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, kind := range []string{"artists", "albums"} {
		wg.Add(1)
		go func(kind string) { defer wg.Done(); _, _, err := s.SavedCatalog(ctx, "one", kind); errs <- err }(kind)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, checked, err := s.SavedCatalog(ctx, "one", "albums")
	if err != nil || checked.UnixNano() != 456 || len(got) != 2 || got[0].ID != "A" || got[1].ID != "B" || got[1].ImageURL != "" || got[1].AddedAt.UnixNano() != 123 || !reflect.DeepEqual(got[1].ArtistIDs, []string{"spotify:artist:X"}) {
		t.Fatalf("migration %#v %v %v", got, checked, err)
	}
	if err := s.PutSavedCatalog(ctx, "one", "albums", []music.SavedItem{{ID: "B", Name: "Bee", ImageURL: "https://i.scdn.co/image/new"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, _, err = s.SavedCatalog(ctx, "one", "albums")
	if err != nil || len(got) != 1 || got[0].ImageURL != "https://i.scdn.co/image/new" {
		t.Fatalf("post migration %#v %v", got, err)
	}
}
