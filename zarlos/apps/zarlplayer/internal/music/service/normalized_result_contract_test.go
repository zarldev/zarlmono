package service_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// Coverage describes verified components, not a requested projection or an empty fallback.
func TestNormalizedAlbumCoverage(t *testing.T) {
	s := newServiceFixture(t)
	ctx := t.Context()
	missing, err := s.Get(ctx, music.ALBUM, externalAlbum, music.Query{Policy: music.LocalOnly, Parts: music.Metadata | music.Tracks})
	if err == nil && (missing.Value != nil || missing.State.Parts != 0) {
		t.Fatalf("missing album claimed coverage: %+v", missing)
	}
	fixture := externalAlbumFixture()
	fixture.Tracks = nil // An actual stored empty track snapshot is complete.
	fixture.FetchedAt = time.Now()
	fixture.NextCheck = time.Now().Add(time.Hour)
	if err := s.store.Put(ctx, "a", fixture); err != nil {
		t.Fatal(err)
	}
	verified, err := s.Get(ctx, music.ALBUM, externalAlbum, music.Query{Policy: music.LocalOnly, Parts: music.Metadata | music.Tracks})
	if err != nil || verified.State.Parts != music.Metadata|music.Tracks || verified.State.State != music.Ready || len(verified.Value.(music.Album).Tracks) != 0 {
		t.Fatalf("verified empty snapshot: %+v %v", verified, err)
	}
}

func TestNormalizedTrackProjectionDoesNotReadUnrequestedLyrics(t *testing.T) {
	s := newServiceFixture(t)
	ctx := t.Context()
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	if err := s.store.PutTrackMetadata(ctx, "a", []music.Track{{URI: uri, Title: "Known"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Break only the lyrics table, leaving the track metadata and artwork projections readable.
	db, err := sql.Open("sqlite", filepath.Join(s.dir, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "DROP TABLE lyrics_cache"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "CREATE VIEW lyrics_cache AS SELECT 1 AS broken"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, parts := range []music.AlbumParts{music.Metadata, music.Metadata | music.ArtworkPart} {
		r, err := s.Get(ctx, music.TRACK, uri, music.Query{Policy: music.LocalOnly, Parts: parts})
		if err != nil || r.Value == nil || r.State.Parts&music.Metadata == 0 || r.Value.(music.TrackDetails).Lyrics.State != music.Pending {
			t.Fatalf("parts %v: %+v %v", parts, r, err)
		}
	}
	if _, err := s.Get(ctx, music.TRACK, uri, music.Query{Policy: music.LocalOnly, Parts: music.LyricsPart}); err == nil {
		t.Fatal("requested lyrics unexpectedly bypassed broken storage")
	}
}
