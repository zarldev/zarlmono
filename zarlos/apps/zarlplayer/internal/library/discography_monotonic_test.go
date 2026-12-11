package library_test

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestArtistCatalogMonotonicAcrossStores(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "catalog.db")
	newerStore, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer newerStore.Close()
	olderStore, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer olderStore.Close()

	const account, artist = "account", "artist"
	stamp := time.Now().UTC().Truncate(time.Microsecond)
	newer := stamp.Add(time.Minute)
	albums := []music.SavedItem{{ID: "b", Name: "New B"}, {ID: "a", Name: "New A"}}
	if err := newerStore.PutArtistCatalog(ctx, account, artist, albums, newer); err != nil {
		t.Fatal(err)
	}
	// A stale delta must neither delete B nor change A's name, position or check time.
	if err := olderStore.PutArtistCatalog(ctx, account, artist, []music.SavedItem{{ID: "a", Name: "Old A"}}, stamp); err != nil {
		t.Fatal(err)
	}
	assertArtistCatalogSnapshot(t, olderStore, account, albums, newer)

	// An equal timestamp is permitted to replace payload and ordering.
	equal := []music.SavedItem{{ID: "a", Name: "Equal A"}, {ID: "b", Name: "New B"}}
	if err := olderStore.PutArtistCatalog(ctx, account, artist, equal, newer); err != nil {
		t.Fatal(err)
	}
	assertArtistCatalogSnapshot(t, newerStore, account, equal, newer)
	if err := newerStore.PutArtistCatalog(ctx, account, artist, nil, newer.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	assertArtistCatalogSnapshot(t, olderStore, account, []music.SavedItem{}, newer.Add(time.Minute))
	if err := olderStore.PutArtistCatalog(ctx, account, artist, equal, stamp); err != nil {
		t.Fatal(err)
	}
	assertArtistCatalogSnapshot(t, newerStore, account, []music.SavedItem{}, newer.Add(time.Minute))
}

func TestArtistCatalogStaleWriteAfterLegacyMigration(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "legacy.db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db := fixtureDB(t, path)
	if _, _, _, err := s.ArtistCatalog(ctx, "acct", "unused"); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UTC().Truncate(time.Microsecond)
	legacy := []music.SavedItem{{ID: "a", Name: "Legacy"}, {ID: "b", Name: "Legacy B"}}
	raw, err := json.Marshal([]struct {
		ID   string `json:"ID"`
		Name string `json:"Name"`
	}{{ID: legacy[0].ID, Name: legacy[0].Name}, {ID: legacy[1].ID, Name: legacy[1].Name}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO artist_catalog(account,artist,items,checked_at) VALUES(?,?,?,?)`, "acct", "artist", string(raw), stamp.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if err := s.PutArtistCatalog(ctx, "acct", "artist", []music.SavedItem{{ID: "a", Name: "Old"}}, stamp.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	assertArtistCatalogSnapshot(t, s, "acct", legacy, stamp)
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM artist_catalog WHERE account='acct' AND artist='artist'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("legacy table altered: count=%d err=%v", count, err)
	}
	updated := []music.SavedItem{{ID: "b", Name: "Updated"}}
	if err := s.PutArtistCatalog(ctx, "acct", "artist", updated, stamp.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	assertArtistCatalogSnapshot(t, s, "acct", updated, stamp.Add(time.Minute))
}

func TestArtistCatalogConcurrentLateOlderWriter(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "concurrent.db")
	newerStore, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer newerStore.Close()
	olderStore, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer olderStore.Close()
	stamp := time.Now().UTC().Truncate(time.Microsecond)
	newer := []music.SavedItem{{ID: "a", Name: "New"}, {ID: "b", Name: "B"}}
	done := make(chan struct{})
	results := make(chan error, 2)
	go func() {
		defer close(done)
		results <- newerStore.PutArtistCatalog(ctx, "acct", "artist", newer, stamp.Add(time.Minute))
	}()
	go func() {
		<-done // Simulate an older provider response arriving after the newer commit.
		results <- olderStore.PutArtistCatalog(ctx, "acct", "artist", []music.SavedItem{{ID: "a", Name: "Old"}}, stamp)
	}()
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	assertArtistCatalogSnapshot(t, olderStore, "acct", newer, stamp.Add(time.Minute))
}

func assertArtistCatalogSnapshot(t *testing.T, s *library.Store, account string, want []music.SavedItem, stamp time.Time) {
	t.Helper()
	got, checked, found, err := s.ArtistCatalog(t.Context(), account, "artist")
	if err != nil || !found || !checked.Equal(stamp) || !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog: got=%+v checked=%v found=%v err=%v; want=%+v at %v", got, checked, found, err, want, stamp)
	}
}
