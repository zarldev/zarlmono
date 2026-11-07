package library_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSavedCatalogIsolationAndRollback(t *testing.T) {
	s, err := library.Open(filepath.Join(t.TempDir(), "saved.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	now := time.Now().UTC()
	item := music.SavedItem{ID: "spotify:artist:0123456789012345678901", Name: "Real", ArtistIDs: []string{"spotify:artist:abcdefghijklmnopqrstuv"}, AddedAt: now}
	if err := s.PutSavedCatalog(ctx, "a", "artists", []music.SavedItem{item}, now); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSavedCatalog(ctx, "a", "artists", []music.SavedItem{{ID: ""}}, now); err == nil {
		t.Fatal("invalid replacement succeeded")
	}
	got, checked, err := s.SavedCatalog(ctx, "a", "artists")
	if err != nil || len(got) != 1 || got[0].Name != "Real" || len(got[0].ArtistIDs) != 1 || checked.IsZero() {
		t.Fatalf("rollback: %+v %v %v", got, checked, err)
	}
	for _, pair := range [][2]string{{"b", "artists"}, {"a", "albums"}} {
		other, stamp, err := s.SavedCatalog(ctx, pair[0], pair[1])
		if err != nil || len(other) != 0 || !stamp.IsZero() {
			t.Fatalf("leaked collection: %+v %v %v", other, stamp, err)
		}
	}
	if err := s.PutSavedCatalog(ctx, "a", "artists", nil, now); err != nil {
		t.Fatal(err)
	}
	got, checked, err = s.SavedCatalog(ctx, "a", "artists")
	if err != nil || len(got) != 0 || checked.IsZero() {
		t.Fatalf("verified empty: %+v %v %v", got, checked, err)
	}
}
