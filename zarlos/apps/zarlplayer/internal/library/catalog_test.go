package library_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestCatalogAccountRoundtripAndSnapshots(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "player.db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	first, checked, err := s.Catalog(ctx, "a")
	if err != nil || first != nil || !checked.IsZero() {
		t.Fatalf("initial: %v %v %v", first, checked, err)
	}
	full := music.Playlist{ID: "spotify:playlist:one", Name: "Complete", Tracks: []music.Track{{URI: "spotify:track:one"}}}
	if err = s.Put(ctx, "a", full); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 123, time.UTC)
	lists := []music.Playlist{{ID: full.ID, Name: "Index", Description: "metadata", Version: "abcd", Status: "Folder / Nested"}, {ID: "spotify:playlist:two", Name: "Only in index"}}
	if err = s.PutCatalog(ctx, "a", lists, at); err != nil {
		t.Fatal(err)
	}
	if err = s.PutCatalog(ctx, "b", []music.Playlist{{ID: full.ID, Name: "Another account"}}, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	out, stamp, err := s.Catalog(ctx, "a")
	if err != nil || !stamp.Equal(at) || !reflect.DeepEqual(out, lists) {
		t.Fatalf("roundtrip: %+v %v %v", out, stamp, err)
	}
	if _, err = s.Get(ctx, "a", lists[1].ID); !errors.Is(err, library.ErrNotFound) {
		t.Fatalf("metadata became snapshot: %v", err)
	}
	snap, err := s.Get(ctx, "a", full.ID)
	if err != nil || snap.Name != "Complete" || len(snap.Tracks) != 1 {
		t.Fatalf("snapshot changed: %+v %v", snap, err)
	}
	if err = s.PutCatalog(ctx, "a", nil, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	out, stamp, err = s.Catalog(ctx, "a")
	if err != nil || len(out) != 0 || !stamp.Equal(at.Add(time.Minute)) {
		t.Fatalf("empty replacement: %+v %v %v", out, stamp, err)
	}
	other, _, err := s.Catalog(ctx, "b")
	if err != nil || len(other) != 1 || other[0].Name != "Another account" {
		t.Fatalf("account isolation: %+v %v", other, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err = s.Catalog(ctx, "b")
	if err != nil || len(other) != 1 {
		t.Fatalf("reopen: %+v %v", other, err)
	}
}
func TestPutCatalogRollback(t *testing.T) {
	ctx := t.Context()
	s, err := library.Open(filepath.Join(t.TempDir(), "player.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Now().UTC()
	original := []music.Playlist{{ID: "original", Name: "Original"}}
	if err = s.PutCatalog(ctx, "a", original, at); err != nil {
		t.Fatal(err)
	}
	if err = s.PutCatalog(ctx, "a", []music.Playlist{{ID: "replacement"}, {ID: "replacement"}}, at.Add(time.Hour)); err == nil {
		t.Fatal("expected duplicate rejection")
	}
	out, stamp, err := s.Catalog(ctx, "a")
	if err != nil || !reflect.DeepEqual(out, original) || !stamp.Equal(at) {
		t.Fatalf("rollback: %+v %v %v", out, stamp, err)
	}
}
