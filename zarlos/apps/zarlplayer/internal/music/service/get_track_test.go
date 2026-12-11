package service_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestGetTrackAssemblesCachedLyricsAndFailure(t *testing.T) {
	s := newServiceFixture(t)
	ctx := t.Context()
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	checked := time.Now().Add(-time.Hour)
	track := music.Track{URI: uri, Title: "Actual title", Album: "Actual album", ImageURL: "https://i.scdn.co/image/native-fixture", DurationMS: 34000}
	if err := s.store.PutTrackMetadata(ctx, "a", []music.Track{track}, checked); err != nil {
		t.Fatal(err)
	}
	doc := music.Lyrics{TrackURI: uri, Source: "spotify", Provider: "Spotify", Lines: []music.LyricLine{{Text: "Actual lyrics"}}}
	if err := s.store.PutLyrics(ctx, "a", uri, library.LyricsRecord{Document: doc, CheckedAt: checked, Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.PutLyrics(ctx, "a", uri, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.PutSourceLyrics(ctx, "a", uri, "lrclib", library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	result, err := s.Get(ctx, music.TRACK, uri, music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	details := result.Value.(music.TrackDetails)
	if details.Track.Title != track.Title || details.Album.Name != track.Album || details.Artwork.Ref.ID != track.ImageURL {
		t.Fatalf("unassembled track: %+v", details)
	}
	if details.Lyrics.State != music.Stale || details.Lyrics.Document.Lines[0].Text != "Actual lyrics" || details.Lyrics.Source != "spotify" || details.Lyrics.Document.Provider != "Spotify" || details.Lyrics.Problem.HTTPStatus != 403 {
		t.Fatalf("lost cached text or source failure: %+v", details.Lyrics)
	}
	details.Lyrics.Document.Lines[0].Text = "modified"
	again, err := s.Get(ctx, music.LYRICS, uri, music.Query{})
	if err != nil || again.Value.(music.LyricsDetails).Document.Lines[0].Text != "Actual lyrics" {
		t.Fatalf("lyrics alias: %+v %v", again, err)
	}
}

func TestGetLyricsCachedStale503AndNoDataComponent(t *testing.T) {
	s := newServiceFixture(t)
	ctx := t.Context()
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	old := music.Lyrics{TrackURI: uri, Provider: "Spotify", Lines: []music.LyricLine{{Text: "kept"}}}
	if err := s.store.PutLyrics(ctx, "a", uri, library.LyricsRecord{Document: old, Outcome: "success", CheckedAt: time.Now().Add(-25 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.PutLyrics(ctx, "a", uri, library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	r, err := s.Get(ctx, music.LYRICS, uri, music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	d := r.Value.(music.LyricsDetails)
	if d.State != music.Stale || !d.Document.Cached || d.Document.RefreshError != "lyrics HTTP status 503" || d.Problem == nil || d.Problem.HTTPStatus != 503 || r.Updated != nil {
		t.Fatalf("cached 503: %+v", r)
	}
	d.Document.Lines[0].Text = "mutated"
	// A different URI with no positive document projects a component, not a Get error.
	missing := "spotify:track:0123456789ABCDEFGHIJKM"
	if err := s.store.PutLyrics(ctx, "a", missing, library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	r, err = s.Get(ctx, music.LYRICS, missing, music.Query{})
	if err != nil || r.Value.(music.LyricsDetails).State != music.Unavailable || r.Value.(music.LyricsDetails).Problem.HTTPStatus != 503 || r.Updated != nil {
		t.Fatalf("no-data 503: %+v %v", r, err)
	}
	r, err = s.Get(ctx, music.LYRICS, uri, music.Query{})
	if err != nil || r.Value.(music.LyricsDetails).Document.Lines[0].Text != "kept" {
		t.Fatalf("document clone: %+v %v", r, err)
	}
}

func TestGetTrackWithoutLyricsStillUsable(t *testing.T) {
	s := newServiceFixture(t)
	ctx := t.Context()
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	if err := s.store.PutTrackMetadata(ctx, "a", []music.Track{{URI: uri, Title: "Known"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.store.PutSourceLyrics(ctx, "a", uri, "lrclib", library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	result, err := s.Get(ctx, music.TRACK, uri, music.Query{})
	if err != nil || result.Value.(music.TrackDetails).Lyrics.State != music.Pending || result.State.State != music.Ready {
		t.Fatalf("lyrics outage broke track: %+v %v", result, err)
	}
}
