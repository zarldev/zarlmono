package service_test

import (
	"errors"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestLyricsOffsetCanonicalGetAndSnapshot(t *testing.T) {
	ctx := t.Context()
	f := newOffsetLyricsFixture(t)
	s, e := f.Service, f.engine
	uri := offsetLyricsURI
	if err := f.store.PutTrackMetadata(ctx, "a", []music.Track{{URI: uri, Title: "song"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	r, err := s.Get(ctx, music.TRACK, uri, music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Value.(music.TrackDetails).Lyrics.Document.OffsetSet {
		t.Fatal("offset unexpectedly set")
	}
	if err := s.SetLyricsOffset(ctx, uri, "spotify", 200); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []music.Kind{music.LYRICS, music.TRACK} {
		r, err = s.Get(ctx, kind, uri, music.Query{Policy: music.LocalOnly})
		if err != nil {
			t.Fatal(err)
		}
		var got music.Lyrics
		if kind == music.TRACK {
			got = r.Value.(music.TrackDetails).Lyrics.Document
		} else {
			got = r.Value.(music.LyricsDetails).Document
		}
		if !got.OffsetSet || got.OffsetMS != 200 || got.Lines[0].StartMS != 500 {
			t.Fatalf("%s: %+v", kind, got)
		}
	}
	e.mu.Lock()
	e.state.Track = music.Track{URI: uri}
	e.mu.Unlock()
	if details := s.Snapshot().Details; details == nil || !details.Lyrics.Document.OffsetSet || details.Lyrics.Document.OffsetMS != 200 {
		t.Fatalf("snapshot: %+v", details)
	}
	if err := s.SetLyricsOffset(ctx, uri, "spotify", 0); err != nil {
		t.Fatal(err)
	}
	if r, err := s.Get(ctx, music.LYRICS, uri, music.Query{}); err != nil || !r.Value.(music.LyricsDetails).Document.OffsetSet || r.Value.(music.LyricsDetails).Document.OffsetMS != 0 {
		t.Fatalf("zero reset: %+v %v", r, err)
	}
	for _, tc := range []struct {
		uri, source string
		offset      int64
	}{{uri, "lrclib", 1}, {uri, "spotify", 5001}, {"other", "spotify", 1}} {
		if err := s.SetLyricsOffset(ctx, tc.uri, tc.source, tc.offset); err == nil {
			t.Fatalf("accepted %+v", tc)
		}
	}
	e.mu.Lock()
	e.state.Account = "other"
	e.mu.Unlock()
	if err := s.SetLyricsOffset(ctx, uri, "spotify", 300); !errors.Is(err, service.ErrLibraryNotConnected) {
		t.Fatalf("cross-account: %v", err)
	}
	if got, set, err := f.store.GetLyricsOffset(ctx, "a", uri, "spotify"); err != nil || !set || got != 0 {
		t.Fatalf("changed preference: %d %v %v", got, set, err)
	}
}
