package service_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestLegacyOpenUsesGetMemo(t *testing.T) {
	s := newServiceFixture(t)
	ctx := t.Context()
	p := externalAlbumFixture()
	p.FetchedAt, p.NextCheck = time.Now(), time.Now().Add(time.Hour)
	if err := s.store.Put(ctx, "a", p); err != nil {
		t.Fatal(err)
	}
	first, err := s.Open(ctx, p.ID, false)
	if err != nil || first.ID != p.ID {
		t.Fatalf("open: %+v %v", first, err)
	}
	if err := s.store.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := s.Get(ctx, music.ALBUM, p.ID, music.Query{Parts: music.Metadata | music.Tracks})
	if err != nil || r.State.Layer != music.Memory {
		t.Fatalf("shared memo: %+v %v", r, err)
	}
}

func TestLegacyOpenRejectsNonCanonicalID(t *testing.T) {
	s := newServiceFixture(t)
	if _, err := s.Open(t.Context(), "spotify:playlist:p", false); err == nil {
		t.Fatal("opaque ID bypassed Get validation")
	}
}
