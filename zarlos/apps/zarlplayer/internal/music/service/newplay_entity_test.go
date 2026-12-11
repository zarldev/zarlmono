package service_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestPlayEntityDetailsAndDuplicateContext(t *testing.T) {
	s := newServiceFixture(t)
	ctx := t.Context()
	a := "spotify:track:0123456789ABCDEFGHIJKL"
	b := "spotify:track:0123456789ABCDEFGHIJKM"
	for _, uri := range []string{a, b} {
		if err := s.store.PutTrackMetadata(ctx, "a", []music.Track{{URI: uri, Title: uri}}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	ref := music.Ref{Kind: music.TRACK, ID: a}
	state, err := s.PlayEntity(ctx, music.TRACK, a, music.PlayOptions{Context: []music.Ref{ref, {Kind: music.TRACK, ID: b}, ref}, Index: 0})
	if err != nil {
		t.Fatal(err)
	}
	if state.Details == nil || state.Details.Track.URI != a {
		t.Fatalf("missing details: %+v", state)
	}
	state.Details.Track.Title = "mutated"
	if s.Snapshot().Details.Track.Title != a {
		t.Fatal("shared snapshot details")
	}
	if err := s.Action(ctx, music.Action{Kind: "next"}); err != nil || s.Snapshot().Track.URI != b {
		t.Fatalf("context ordering lost: %v", err)
	}
	if err := s.Action(ctx, music.Action{Kind: "next"}); err != nil || s.Snapshot().Track.URI != a {
		t.Fatalf("duplicate context lost: %v", err)
	}
	if _, err := s.PlayEntity(ctx, music.LYRICS, a, music.PlayOptions{}); err == nil {
		t.Fatal("unsupported typed command")
	}
}

func TestGetTrackCachedFailureIndependentOfAudio(t *testing.T) {
	s := newServiceFixture(t)
	ctx := t.Context()
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	if err := s.store.PutTrackMetadata(ctx, "a", []music.Track{{URI: uri, Title: "Known"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.store.PutSourceLyrics(ctx, "a", uri, "lrclib", library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	state, err := s.PlayEntity(ctx, music.TRACK, uri, music.PlayOptions{})
	if err != nil || state.Details == nil || state.Details.Lyrics.State != music.Pending {
		t.Fatalf("audio blocked by lyrics: %+v %v", state, err)
	}
}
