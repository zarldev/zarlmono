package service_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestGetAlbumSummaryPartialAndLocalReadTTL(t *testing.T) {
	s := newServiceFixture(t)
	ctx := t.Context()
	item := music.SavedItem{ID: externalAlbum, Name: "Saved title", Label: "Known label", Released: "2020-02"}
	if err := s.store.PutArtistCatalog(ctx, "a", "spotify:artist:0123456789ABCDEFGHIJKL", []music.SavedItem{item}, time.Now()); err != nil {
		t.Fatal(err)
	}
	q := music.Query{Policy: music.LocalOnly, Parts: music.Metadata | music.Tracks}
	r, err := s.Get(ctx, music.ALBUM, externalAlbum, q)
	if err != nil || r.State.State != music.Partial || r.State.Parts != music.Metadata || r.State.RefreshProblem == nil || !r.State.VerifiedAt.IsZero() || r.Value.(music.Album).Name != "Saved title" || r.Value.(music.Album).Label != "Known label" || r.Updated != nil {
		t.Fatalf("partial %+v %v", r, err)
	}
	metadata, err := s.Get(ctx, music.ALBUM, externalAlbum, music.Query{Policy: music.LocalOnly, Parts: music.Metadata})
	if err != nil || !metadata.State.VerifiedAt.IsZero() || metadata.State.NextCheck.Before(time.Now()) || metadata.State.NextCheck.After(time.Now().Add(6*time.Minute)) {
		t.Fatalf("summary TTL %+v %v", metadata, err)
	}
}
