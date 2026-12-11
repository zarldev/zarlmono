package library_test

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestCatalogImageRoundtripAndAccountIsolation(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2025, 4, 5, 6, 7, 8, 9, time.UTC)
	want := []music.Playlist{{ID: "one", Name: "One", Description: "Description", Version: "v1", Status: "Folder", ImageURL: "demo://cover"}}
	if err := s.PutCatalog(ctx, "a", want, at); err != nil {
		t.Fatal(err)
	}
	if err := s.PutCatalog(ctx, "b", []music.Playlist{{ID: "one", ImageURL: "other://cover"}}, at); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, checked, err := s.Catalog(ctx, "a")
	if err != nil || !reflect.DeepEqual(got, want) || !checked.Equal(at) {
		t.Fatalf("catalog: %+v %v %v", got, checked, err)
	}
	other, _, err := s.Catalog(ctx, "b")
	if err != nil || len(other) != 1 || other[0].ImageURL != "other://cover" {
		t.Fatalf("other account: %+v %v", other, err)
	}
}

func TestCatalogImageLegacyMigrationPreservesRows(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2024, 3, 2, 1, 0, 0, 0, time.UTC)
	for _, stmt := range []string{
		`CREATE TABLE catalog_items (account TEXT NOT NULL, id TEXT NOT NULL, name TEXT NOT NULL, description TEXT NOT NULL, version TEXT NOT NULL, folder TEXT NOT NULL, position INTEGER NOT NULL, PRIMARY KEY(account,id))`,
		`CREATE TABLE catalog_state (account TEXT PRIMARY KEY, checked_at INTEGER NOT NULL)`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO catalog_items(account,id,name,description,version,folder,position) VALUES(?,?,?,?,?,?,?)`, "a", "one", "One", "Description", "v1", "Folder", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO catalog_state(account,checked_at) VALUES(?,?)`, "a", at.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, checked, err := s.Catalog(ctx, "a")
	want := []music.Playlist{{ID: "one", Name: "One", Description: "Description", Version: "v1", Status: "Folder"}}
	if err != nil || !reflect.DeepEqual(got, want) || !checked.Equal(at) {
		t.Fatalf("migrated: %+v %v %v", got, checked, err)
	}
	want[0].ImageURL = "https://cdn.example/cover"
	if err := s.PutCatalog(ctx, "a", want, at); err != nil {
		t.Fatal(err)
	}
	got, _, err = s.Catalog(ctx, "a")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("updated: %+v %v", got, err)
	}
}

func TestGetImageFromActualSnapshotTracks(t *testing.T) {
	ctx := t.Context()
	s, err := library.Open(filepath.Join(t.TempDir(), "snapshot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := music.Playlist{ID: "one", Tracks: []music.Track{{URI: "one"}, {URI: "two", ImageURL: "demo://track-cover"}, {URI: "three", ImageURL: "different"}}}
	if err := s.Put(ctx, "a", p); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "b", music.Playlist{ID: "one", Tracks: []music.Track{{URI: "other", ImageURL: "other://cover"}}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, "a", "one")
	if err != nil || got.ImageURL != "demo://track-cover" {
		t.Fatalf("snapshot image: %+v %v", got, err)
	}
	other, err := s.Get(ctx, "b", "one")
	if err != nil || other.ImageURL != "other://cover" {
		t.Fatalf("other image: %+v %v", other, err)
	}
}
