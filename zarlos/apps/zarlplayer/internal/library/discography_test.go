package library_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestArtistCatalogPersistenceIsolationAndFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	artist := "spotify:artist:0123456789012345678901"
	_, _, found, err := store.ArtistCatalog(ctx, "a", artist)
	if err != nil || found {
		t.Fatalf("missing: %v %v", found, err)
	}
	stamp := time.Now().UTC().Truncate(time.Microsecond)
	want := []music.SavedItem{{ID: "album", Name: "title", ImageURL: "https://image.example/1", ArtistIDs: []string{"artist"}}}
	if err := store.PutArtistCatalog(ctx, "a", artist, want, stamp); err != nil {
		t.Fatal(err)
	}
	if err := store.PutArtistCatalog(ctx, "b", artist, nil, stamp); err != nil {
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
	got, checked, found, err := store.ArtistCatalog(ctx, "a", artist)
	if err != nil || !found || !checked.Equal(stamp) || !reflect.DeepEqual(got, want) {
		t.Fatalf("reopen: %+v %v %v %v", got, checked, found, err)
	}
	got[0].ArtistIDs[0] = "modified"
	empty, _, found, err := store.ArtistCatalog(ctx, "b", artist)
	if err != nil || !found || empty == nil || len(empty) != 0 {
		t.Fatalf("true empty: %+v %v %v", empty, found, err)
	}
	_, _, found, err = store.ArtistCatalog(ctx, "c", artist)
	if err != nil || found {
		t.Fatalf("account leaked: %v %v", found, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := store.PutArtistCatalog(canceled, "a", artist, nil, stamp.Add(time.Hour)); err == nil {
		t.Fatal("canceled write succeeded")
	}
	got, checked, found, err = store.ArtistCatalog(ctx, "a", artist)
	if err != nil || !found || !checked.Equal(stamp) || !reflect.DeepEqual(got, want) {
		t.Fatalf("failed write erased snapshot: %+v %v %v %v", got, checked, found, err)
	}
}

func TestArtistCatalogDeltaAndRollback(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "delta.db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db := fixtureDB(t, path)
	artist := "spotify:artist:0123456789012345678901"
	first := []music.SavedItem{{ID: "a", Name: "A", ImageURL: "image", ArtistIDs: []string{"artist"}}, {ID: "b", Name: "B"}}
	stamp := time.Now().UTC()
	if err := s.PutArtistCatalog(ctx, "acct", artist, first, stamp); err != nil {
		t.Fatal(err)
	}
	for _, ddl := range []string{
		`CREATE TABLE counts(op TEXT NOT NULL)`,
		`CREATE TRIGGER count_update AFTER UPDATE ON artist_catalog_items BEGIN INSERT INTO counts VALUES('update'); END`,
		`CREATE TRIGGER count_delete AFTER DELETE ON artist_catalog_items BEGIN INSERT INTO counts VALUES('delete'); END`,
		`CREATE TRIGGER count_insert AFTER INSERT ON artist_catalog_items BEGIN INSERT INTO counts VALUES('insert'); END`,
	} {
		if _, err := db.ExecContext(ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}
	next := stamp.Add(time.Minute)
	if err := s.PutArtistCatalog(ctx, "acct", artist, first, next); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM counts`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("unchanged membership updated: %d %v", count, err)
	}
	second := []music.SavedItem{{ID: "b", Name: "B"}, {ID: "c", Name: "C"}}
	if err := s.PutArtistCatalog(ctx, "acct", artist, second, next.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	for op, want := range map[string]int{"update": 1, "delete": 1, "insert": 1} {
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM counts WHERE op=?`, op).Scan(&count); err != nil || count != want {
			t.Fatalf("%s: %d %v", op, count, err)
		}
	}
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_album BEFORE INSERT ON artist_catalog_items WHEN NEW.album_id='bad' BEGIN SELECT RAISE(FAIL,'bad album'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.PutArtistCatalog(ctx, "acct", artist, []music.SavedItem{{ID: "new"}, {ID: "bad"}}, next.Add(2*time.Minute)); err == nil {
		t.Fatal("expected transaction failure")
	}
	got, checked, found, err := s.ArtistCatalog(ctx, "acct", artist)
	if err != nil || !found || !checked.Equal(next.Add(time.Minute)) || !reflect.DeepEqual(got, second) {
		t.Fatalf("rollback: %+v %v %v %v", got, checked, found, err)
	}
}

func TestArtistCatalogLegacyMigration(t *testing.T) {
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
	raw := `[{"ID":"album","Name":"Legacy","ArtistIDs":["artist"],"ImageURL":"source"}]`
	stamp := time.Now().UTC().UnixNano()
	if _, err := db.ExecContext(ctx, `INSERT INTO artist_catalog VALUES(?,?,?,?)`, "acct", "artist", raw, stamp); err != nil {
		t.Fatal(err)
	}
	got, checked, found, err := s.ArtistCatalog(ctx, "acct", "artist")
	if err != nil || !found || checked.UnixNano() != stamp || len(got) != 1 || got[0].ImageURL != "source" || len(got[0].ArtistIDs) != 1 || !got[0].AddedAt.IsZero() {
		t.Fatalf("migration: %+v %v %v %v", got, checked, found, err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM artist_catalog WHERE account='acct'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("legacy erased: %d %v", count, err)
	}
}
