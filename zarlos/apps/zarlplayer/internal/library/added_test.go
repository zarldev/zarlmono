package library_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestAddedAtMigrationAndRoundTrip(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.db")
	// Create an old-schema database containing a cached playlist and its track.
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE playlists (account TEXT NOT NULL, id TEXT NOT NULL, name TEXT NOT NULL, description TEXT NOT NULL, version TEXT NOT NULL, fetched_at INTEGER NOT NULL, next_check INTEGER NOT NULL, PRIMARY KEY(account,id))`,
		`CREATE TABLE tracks (account TEXT NOT NULL, playlist_id TEXT NOT NULL, position INTEGER NOT NULL, uri TEXT NOT NULL, title TEXT NOT NULL, artist TEXT NOT NULL, album TEXT NOT NULL, image_url TEXT NOT NULL, duration_ms INTEGER NOT NULL, PRIMARY KEY(account,playlist_id,position))`,
		`INSERT INTO playlists VALUES ('account','list','List','','',1000000000,2000000000)`,
		`INSERT INTO tracks VALUES ('account','list',0,'same','Old title','Old artist','Old album','image',1234)`,
	} {
		if _, err := old.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	legacy, err := store.Get(ctx, "account", "list")
	if err != nil {
		t.Fatal(err)
	}
	if len(legacy.Tracks) != 1 || !legacy.Tracks[0].AddedAt.IsZero() || legacy.Tracks[0].Title != "Old title" {
		t.Fatalf("migrated track: %+v", legacy.Tracks)
	}
	first := time.UnixMilli(1700000000123).UTC()
	second := time.UnixMilli(1700000100456).UTC()
	legacy.Tracks = []music.Track{
		{URI: "same", Title: "First", Artist: "Artist 1", Album: "Album 1", ImageURL: "cover 1", DurationMS: 1234, AddedAt: first},
		{URI: "same", Title: "Second", Artist: "Artist 2", Album: "Album 2", ImageURL: "cover 2", DurationMS: 5678, AddedAt: second},
		{URI: "other", Title: "Unknown", DurationMS: 9},
	}
	if err := store.Put(ctx, "account", legacy); err != nil {
		t.Fatal(err)
	}
	for _, get := range []func() (music.Playlist, error){
		func() (music.Playlist, error) { return store.Get(ctx, "account", "list") },
		func() (music.Playlist, error) {
			lists, err := store.List(ctx, "account")
			if err != nil {
				return music.Playlist{}, err
			}
			if len(lists) != 1 {
				t.Fatalf("lists: %d", len(lists))
			}
			return lists[0], nil
		},
	} {
		got, err := get()
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Tracks) != 3 {
			t.Fatalf("tracks: %+v", got.Tracks)
		}
		for i, want := range legacy.Tracks {
			actual := got.Tracks[i]
			if actual.URI != want.URI || actual.Title != want.Title || actual.Artist != want.Artist || actual.Album != want.Album || actual.ImageURL != want.ImageURL || actual.DurationMS != want.DurationMS || !actual.AddedAt.Equal(want.AddedAt) || actual.AddedAt.IsZero() != want.AddedAt.IsZero() {
				t.Fatalf("track %d: got %+v, want %+v", i, actual, want)
			}
		}
	}
	// Reopening must be idempotent and must preserve per-position dates.
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.Get(ctx, "account", "list")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Tracks[0].AddedAt.Equal(first) || !got.Tracks[1].AddedAt.Equal(second) || !got.Tracks[2].AddedAt.IsZero() {
		t.Fatalf("reopened dates: %+v", got.Tracks)
	}
}
