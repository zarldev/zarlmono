package library_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSavedUnknownAddedDateStaysUnknown(t *testing.T) {
	s, err := library.Open(filepath.Join(t.TempDir(), "saved.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.PutSavedCatalog(t.Context(), "a", "albums", []music.SavedItem{{ID: "album", Name: "Actual saved album"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	items, _, err := s.SavedCatalog(t.Context(), "a", "albums")
	if err != nil || len(items) != 1 || !items[0].AddedAt.IsZero() {
		t.Fatalf("invented date for unknown added time: %+v %v", items, err)
	}
}
