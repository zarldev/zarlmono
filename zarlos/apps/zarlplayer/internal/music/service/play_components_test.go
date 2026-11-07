package service_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestPlayComponentsDoNotWaitForLyrics(t *testing.T) {
	s, store, engine := newMigrationLyricsFixture(t)
	ctx := t.Context()
	album := "spotify:album:0123456789ABCDEFGHIJKL"
	image := "https://i.scdn.co/image/0123456789abcdef"
	track := music.Track{URI: migratedLyricsA, Title: "Track CASE", Artist: "Artist CASE", Artists: []music.Artist{{URI: "spotify:artist:0123456789ABCDEFGHIJKL", Name: "Artist CASE"}}, Album: "Album CASE", AlbumURI: album, ImageURL: image, DurationMS: 123000}
	if err := store.PutTrackMetadata(ctx, "a", []music.Track{track}, time.Now()); err != nil {
		t.Fatal(err)
	}
	engine.mu.Lock()
	engine.entered = make(chan struct{}, 1)
	engine.release = make(chan struct{})
	engine.failure = &music.LyricsHTTPError{Status: 503}
	engine.mu.Unlock()
	start := time.Now()
	state, err := s.PlayEntity(ctx, music.TRACK, migratedLyricsA, music.PlayOptions{})
	if err != nil || !state.Playing || state.Ended || state.Details == nil || state.Details.Album.ID != album || state.Details.Artwork.Ref.ID != image || len(state.Details.Artists) != 1 || state.Details.Lyrics.State != music.Pending {
		t.Fatalf("play components: %+v %v", state, err)
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("play waited for provider")
	}
	select {
	case <-engine.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("provider did not start")
	}
	joined := make(chan error, 1)
	go func() {
		_, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{Parts: music.LyricsPart})
		joined <- err
	}()
	again, err := s.PlayEntity(ctx, music.TRACK, migratedLyricsA, music.PlayOptions{})
	if err != nil || again.Details == nil || engine.count() != 1 {
		t.Fatalf("duplicate flight: %+v %v calls=%d", again, err, engine.count())
	}
	close(engine.release)
	select {
	case err := <-joined:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("lyrics waiter did not complete")
	}
	got, err := s.Get(ctx, music.TRACK, migratedLyricsA, music.Query{Parts: music.Metadata | music.LyricsPart, Policy: music.LocalOnly})
	d, ok := got.Value.(music.TrackDetails)
	if err != nil || !ok || d.Track.URI != migratedLyricsA || d.Album.ID != album || d.Lyrics.State != music.Unavailable || d.Lyrics.Problem == nil || d.Lyrics.Problem.HTTPStatus != 503 || d.Lyrics.RetryAt.IsZero() || engine.count() != 1 || !s.Snapshot().Playing || s.Snapshot().Ended {
		t.Fatalf("lyrics failure changed audio or components: %+v %v calls=%d", got, err, engine.count())
	}
}
func TestPlayComponentsStaleLyricsAndSelectedPlaylistIndex(t *testing.T) {
	s, store, engine := newMigrationLyricsFixture(t)
	ctx := t.Context()
	a := music.Track{URI: migratedLyricsA, Title: "One", Album: "Same name", AlbumURI: "spotify:album:0123456789ABCDEFGHIJKL"}
	b := music.Track{URI: migratedLyricsB, Title: "Two", Album: "Same name"}
	if err := store.PutTrackMetadata(ctx, "a", []music.Track{a, b}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Document: music.Lyrics{TrackURI: migratedLyricsA, Lines: []music.LyricLine{{Text: "MiXeD CaSe"}}}, CheckedAt: time.Now().Add(-48 * time.Hour), Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	state, err := s.PlayEntity(ctx, music.TRACK, migratedLyricsA, music.PlayOptions{})
	if err != nil || state.Details == nil || state.Details.Lyrics.State != music.Stale || state.Details.Lyrics.Document.Lines[0].Text != "MiXeD CaSe" || state.Details.Lyrics.Source != "spotify" || engine.count() != 0 {
		t.Fatalf("stale cache: details=%+v %v calls=%d", state.Details, err, engine.count())
	}
	id := "spotify:playlist:0123456789ABCDEFGHIJKL"
	albumID := "spotify:album:0123456789ABCDEFGHIJKL"
	for _, key := range []string{id, albumID} {
		if err := store.Put(ctx, "a", music.Playlist{ID: key, Name: "Two tracks", Tracks: []music.Track{a, b}, FetchedAt: time.Now(), NextCheck: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, index := range []int{0, 1} {
		played, e := s.PlayEntity(ctx, music.PLAYLIST, id, music.PlayOptions{Index: index})
		expected := []string{migratedLyricsA, migratedLyricsB}[index]
		if e != nil || played.Track.URI != expected || played.Details == nil || played.Details.Track.URI != expected {
			t.Fatalf("index %d: %+v %v", index, played, e)
		}
	}
	playedAlbum, err := s.PlayEntity(ctx, music.ALBUM, albumID, music.PlayOptions{Index: 1})
	if err != nil || playedAlbum.Track.URI != migratedLyricsB || playedAlbum.Details == nil || playedAlbum.Details.Track.URI != migratedLyricsB {
		t.Fatalf("album selected track: %+v %v", playedAlbum, err)
	}
	for _, index := range []int{-1, 2} {
		if _, e := s.PlayEntity(ctx, music.PLAYLIST, id, music.PlayOptions{Index: index}); e == nil {
			t.Fatalf("accepted invalid index %d", index)
		}
	}
}
func TestGetTrackAlbumIdentityFromPersistedMetadata(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	album := "spotify:album:0123456789ABCDEFGHIJKM"
	track := music.Track{URI: uri, Title: "TITLE", Album: "Same display name", AlbumURI: album, Label: "Label", Released: "2024", ImageURL: "https://i.scdn.co/image/0123456789abcdef"}
	if err := f.store.PutTrackMetadata(ctx, "a", []music.Track{track}, time.Now()); err != nil {
		t.Fatal(err)
	}
	r, err := f.Get(ctx, music.TRACK, uri, music.Query{Parts: music.Metadata, Policy: music.LocalOnly})
	d, ok := r.Value.(music.TrackDetails)
	if err != nil || !ok || d.Album.ID != album || d.Track.AlbumURI != album || d.Album.Label != track.Label || d.Album.Released != track.Released || d.Album.ImageURL != track.ImageURL {
		t.Fatalf("persisted album identity: %+v %v", r, err)
	}
}
