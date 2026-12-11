package library_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestTrackMetadataDurableAndLegacy(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.sqlite")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	uri := "spotify:track:one"
	old := time.Now().Add(-8 * 24 * time.Hour).UTC().Truncate(time.Second)
	first := music.Track{URI: uri, Title: "legacy", ImageURL: "image", Label: "label", Released: "2020", DurationMS: 123, AddedAt: time.Now()}
	if err := s.Put(ctx, "alice", music.Playlist{ID: "one", FetchedAt: old, Tracks: []music.Track{first, {URI: "spotify:episode:x", Title: "skip"}}}); err != nil {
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
	db := fixtureDB(t, path)
	// Emulate a database created before object metadata existed.
	if _, err := db.ExecContext(ctx, `DELETE FROM track_metadata`); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetTrackMetadata(ctx, "alice", []string{uri, "spotify:episode:x"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[uri].Track.ImageURL != "image" || got[uri].Track.Label != "label" || got[uri].Track.Released != "2020" || got[uri].Track.DurationMS != 123 || !got[uri].Track.AddedAt.IsZero() || !got[uri].CheckedAt.Equal(old) {
		t.Fatalf("backfilled object: %+v", got)
	}
	other, err := s.GetTrackMetadata(ctx, "bob", []string{uri})
	if err != nil || len(other) != 0 {
		t.Fatalf("account leak: %v %v", other, err)
	}
	newer := time.Now().UTC().Truncate(time.Second)
	if err := s.PutTrackMetadata(ctx, "alice", []music.Track{{URI: uri, Title: "updated", AddedAt: time.Now()}}, newer); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "alice", music.Playlist{ID: "two", FetchedAt: old, Tracks: []music.Track{first}}); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetTrackMetadata(ctx, "alice", []string{uri})
	if err != nil || got[uri].Track.Title != "updated" || !got[uri].CheckedAt.Equal(newer) {
		t.Fatalf("older snapshot overwrote object: %+v %v", got, err)
	}
	entries, err := s.Get(ctx, "alice", "one")
	if err != nil || entries.Tracks[0].AddedAt.IsZero() {
		t.Fatalf("entry date lost: %+v %v", entries, err)
	}
}

func TestTrackMetadataChunkAndRollback(t *testing.T) {
	s := testStoreDB(t)
	ctx := t.Context()
	uris := make([]string, 1001)
	for i := range uris {
		uris[i] = "spotify:track:" + string(rune(0x1000+i))
	}
	got, err := s.GetTrackMetadata(ctx, "account", uris)
	if err != nil || len(got) != 0 {
		t.Fatalf("chunk: %v %v", len(got), err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_metadata BEFORE INSERT ON track_metadata BEGIN SELECT RAISE(FAIL,'rejected'); END`); err != nil {
		t.Fatal(err)
	}
	err = s.Put(ctx, "account", music.Playlist{ID: "reject", Tracks: []music.Track{{URI: "spotify:track:valid"}}})
	if err == nil {
		t.Fatal("expected metadata failure")
	}
	if _, err = s.Get(ctx, "account", "reject"); !errors.Is(err, library.ErrNotFound) {
		t.Fatalf("snapshot committed despite metadata failure: %v", err)
	}
}
