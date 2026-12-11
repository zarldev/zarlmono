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

func TestReleaseMigrationAndRoundTrip(t *testing.T) {
	for _, addedColumn := range []bool{false, true} {
		name := "without_added_at"
		if addedColumn {
			name = "with_added_at"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "library.db")
			old, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			trackSchema := `CREATE TABLE tracks (account TEXT NOT NULL, playlist_id TEXT NOT NULL, position INTEGER NOT NULL, uri TEXT NOT NULL, title TEXT NOT NULL, artist TEXT NOT NULL, album TEXT NOT NULL, image_url TEXT NOT NULL, duration_ms INTEGER NOT NULL, PRIMARY KEY(account,playlist_id,position))`
			trackInsert := `INSERT INTO tracks(account,playlist_id,position,uri,title,artist,album,image_url,duration_ms) VALUES ('account','list',0,'same','Old title','Old artist','Old album','image',1234)`
			if addedColumn {
				trackSchema = `CREATE TABLE tracks (account TEXT NOT NULL, playlist_id TEXT NOT NULL, position INTEGER NOT NULL, uri TEXT NOT NULL, title TEXT NOT NULL, artist TEXT NOT NULL, album TEXT NOT NULL, image_url TEXT NOT NULL, duration_ms INTEGER NOT NULL, added_at INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(account,playlist_id,position))`
				trackInsert = `INSERT INTO tracks(account,playlist_id,position,uri,title,artist,album,image_url,duration_ms,added_at) VALUES ('account','list',0,'same','Old title','Old artist','Old album','image',1234,1700000000123)`
			}
			for _, statement := range []string{
				`CREATE TABLE playlists (account TEXT NOT NULL, id TEXT NOT NULL, name TEXT NOT NULL, description TEXT NOT NULL, version TEXT NOT NULL, fetched_at INTEGER NOT NULL, next_check INTEGER NOT NULL, PRIMARY KEY(account,id))`,
				trackSchema,
				`INSERT INTO playlists VALUES ('account','list','List','','',1000000000,2000000000)`,
				trackInsert,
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
			if len(legacy.Tracks) != 1 || legacy.Tracks[0].Title != "Old title" || legacy.Tracks[0].Label != "" || legacy.Tracks[0].Released != "" || legacy.Tracks[0].AddedAt.IsZero() == addedColumn {
				t.Fatalf("migrated track: %+v", legacy.Tracks)
			}
			first := time.UnixMilli(1700000000123).UTC()
			legacy.Tracks = []music.Track{
				{URI: "same", Title: "First", Label: "Label A", Released: "2024", AddedAt: first},
				{URI: "same", Title: "Second", Label: "Label B", Released: "2024-02-29", AddedAt: first.Add(time.Hour)},
				{URI: "other", Title: "Unknown"},
			}
			if err := store.Put(ctx, "account", legacy); err != nil {
				t.Fatal(err)
			}
			check := func(got music.Playlist) {
				t.Helper()
				if len(got.Tracks) != 3 {
					t.Fatalf("tracks: %+v", got.Tracks)
				}
				for i, want := range legacy.Tracks {
					actual := got.Tracks[i]
					if actual.URI != want.URI || actual.Title != want.Title || actual.Label != want.Label || actual.Released != want.Released || !actual.AddedAt.Equal(want.AddedAt) || actual.AddedAt.IsZero() != want.AddedAt.IsZero() {
						t.Fatalf("track %d: got %+v, want %+v", i, actual, want)
					}
				}
			}
			got, err := store.Get(ctx, "account", "list")
			if err != nil {
				t.Fatal(err)
			}
			check(got)
			lists, err := store.List(ctx, "account")
			if err != nil {
				t.Fatal(err)
			}
			if len(lists) != 1 {
				t.Fatalf("lists: %+v", lists)
			}
			check(lists[0])
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := library.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			got, err = reopened.Get(ctx, "account", "list")
			if err != nil {
				t.Fatal(err)
			}
			check(got)
		})
	}
}
