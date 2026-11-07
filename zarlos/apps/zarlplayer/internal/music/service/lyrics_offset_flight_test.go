package service_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestLyricsOffsetSurvivesInFlightProviderRefresh(t *testing.T) {
	ctx := t.Context()
	s, store, e := newMigrationLyricsFixture(t)
	stale := music.Lyrics{TrackURI: migratedLyricsA, Source: "spotify", Synced: true, Lines: []music.LyricLine{{StartMS: 20, Text: "old"}}}
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Document: stale, Outcome: "success", CheckedAt: time.Now().Add(-25 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.entered = make(chan struct{}, 1)
	e.release = make(chan struct{})
	e.mu.Unlock()
	result, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{Policy: music.Revalidate})
	if err != nil || result.Updated == nil {
		t.Fatalf("expected stale update: %+v %v", result, err)
	}
	select {
	case <-e.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("provider did not start")
	}
	if err := s.SetLyricsOffset(ctx, migratedLyricsA, "spotify", -300); err != nil {
		t.Fatal(err)
	}
	close(e.release)
	select {
	case <-result.Updated:
	case <-time.After(3 * time.Second):
		t.Fatal("provider did not finish")
	}
	r, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	got := r.Value.(music.LyricsDetails).Document
	if !got.OffsetSet || got.OffsetMS != -300 || got.Lines[0].Text != "MiXeD CaSe" || got.Lines[0].StartMS != 20 {
		t.Fatalf("lost local offset or wire text: %+v", got)
	}
	if e.count() != 1 {
		t.Fatalf("unexpected provider requests: %d", e.count())
	}
}
