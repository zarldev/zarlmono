package service_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func playbackIngestFixture(t *testing.T, observed music.Track) (*serviceFixture, *playbackContractEngine) {
	t.Helper()
	f := newServiceFixture(t)
	if err := f.Service.Close(); err != nil {
		t.Fatal(err)
	}
	e := &playbackContractEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, observed: observed}
	f.Service = service.New(t.Context(), f.store, e, f.dir, "a")
	t.Cleanup(func() {
		if err := f.Service.Close(); err != nil {
			t.Error(err)
		}
	})
	return f, e
}

func TestPlaybackIngestPublishesCanonicalObjectAndPreservesLyrics(t *testing.T) {
	ctx := t.Context()
	uri, album := "spotify:track:0123456789ABCDEFGHIJKL", "spotify:album:0123456789ABCDEFGHIJKM"
	oldStamp := time.Now().UTC().Add(-time.Hour)
	newStamp := oldStamp.Add(30 * time.Second)
	old := music.Track{URI: uri, Title: "old", Album: "old album", AlbumURI: album, Label: "old label", Released: "2020", ImageURL: "https://i.scdn.co/image/old"}
	fresh := old
	fresh.Title, fresh.Album, fresh.Label, fresh.Released = "native", "native album", "native label", "2025-06-01"
	fresh.Artists = []music.Artist{{URI: "spotify:artist:0123456789ABCDEFGHIJKL", Name: "Native artist"}}
	fresh.ImageURL = "https://i.scdn.co/image/native"
	fresh.MetadataCheckedAt = newStamp
	fresh.AddedAt = oldStamp
	s, engine := playbackIngestFixture(t, fresh)
	if err := s.store.PutTrackMetadata(ctx, "a", []music.Track{old}, oldStamp); err != nil {
		t.Fatal(err)
	}
	putPlaybackPlaylist(t, s, "p", []music.Track{old})
	if err := s.store.PutLyrics(ctx, "a", uri, library.LyricsRecord{Document: music.Lyrics{TrackURI: uri, Lines: []music.LyricLine{{Text: "keep lyrics"}}}, CheckedAt: oldStamp, Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	q := music.Query{Parts: music.Metadata | music.LyricsPart, Policy: music.LocalOnly}
	before, err := s.Get(ctx, music.TRACK, uri, q)
	if err != nil || before.Value.(music.TrackDetails).Track.Title != "old" {
		t.Fatalf("initial Get: %+v %v", before, err)
	}
	lyricsBefore, err := s.Get(ctx, music.LYRICS, uri, music.Query{Parts: music.LyricsPart, Policy: music.LocalOnly})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PlayEntity(ctx, music.PLAYLIST, playbackPlaylistID("p"), music.PlayOptions{}); err != nil {
		t.Fatal(err)
	}
	awaitPlaybackObject(t, s, uri, "native")
	stored, err := s.store.GetTrackMetadata(ctx, "a", []string{uri})
	if err != nil || !stored[uri].CheckedAt.Equal(newStamp) || !stored[uri].Track.AddedAt.IsZero() {
		t.Fatalf("object: %+v %v", stored, err)
	}
	playlist, err := s.store.Get(ctx, "a", playbackPlaylistID("p"))
	if err != nil || playlist.Tracks[0].ImageURL != fresh.ImageURL {
		t.Fatalf("context artwork: %+v %v", playlist, err)
	}
	check := func(label string, d music.TrackDetails) {
		t.Helper()
		if d.Track.Title != fresh.Title || d.Track.Label != fresh.Label || d.Track.Released != fresh.Released || d.Track.ImageURL != fresh.ImageURL || d.Track.AlbumURI != album || !d.Track.MetadataCheckedAt.Equal(newStamp) || !d.Track.AddedAt.IsZero() || d.Album.ID != album || d.Album.Name != fresh.Album || d.Album.Label != fresh.Label || d.Album.Released != fresh.Released || d.Album.ImageURL != fresh.ImageURL || len(d.Artists) != 1 || d.Artists[0].Name != "Native artist" || d.Artwork.Ref.ID != fresh.ImageURL || d.Artwork.State != music.Pending || len(d.Lyrics.Document.Lines) != 1 || d.Lyrics.Document.Lines[0].Text != "keep lyrics" {
			t.Fatalf("%s: %+v", label, d)
		}
	}
	snapshot := s.Snapshot()
	if snapshot.Details == nil {
		t.Fatal("missing snapshot details")
	}
	check("snapshot", *snapshot.Details)
	after, err := s.Get(ctx, music.TRACK, uri, q)
	if err != nil || !after.State.VerifiedAt.Equal(newStamp) {
		t.Fatalf("Get verification: %+v %v", after, err)
	}
	check("Get", after.Value.(music.TrackDetails))
	lyricsAfter, err := s.Get(ctx, music.LYRICS, uri, music.Query{Parts: music.LyricsPart, Policy: music.LocalOnly})
	if err != nil || lyricsAfter.Value.(music.LyricsDetails).Document.Lines[0].Text != "keep lyrics" || !lyricsAfter.State.VerifiedAt.Equal(lyricsBefore.State.VerifiedAt) {
		t.Fatalf("lyrics changed: %+v %v", lyricsAfter, err)
	}
	engine.mu.Lock()
	engine.observed = oldWithStamp(old, oldStamp)
	engine.mu.Unlock()
	if _, err := s.PlayEntity(ctx, music.PLAYLIST, playbackPlaylistID("p"), music.PlayOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Service.Close(); err != nil {
		t.Fatal(err)
	}
	stale, err := s.store.GetTrackMetadata(ctx, "a", []string{uri})
	if err != nil || stale[uri].Track.Title != "native" || s.Snapshot().Details.Track.Title != "native" {
		t.Fatalf("older observation downgraded object: %+v %v", stale, err)
	}
}

func oldWithStamp(track music.Track, stamp time.Time) music.Track {
	track.MetadataCheckedAt = stamp
	return track
}

func TestPlaybackIngestFailedWriteKeepsGoodMemory(t *testing.T) {
	ctx := t.Context()
	track := music.Track{URI: "spotify:track:0123456789ABCDEFGHIJKL", Title: "good", ImageURL: "https://i.scdn.co/image/good", MetadataCheckedAt: time.Now().Add(-time.Minute)}
	s, engine := playbackIngestFixture(t, track)
	putPlaybackPlaylist(t, s, "p", []music.Track{track})
	if _, err := s.PlayEntity(ctx, music.PLAYLIST, playbackPlaylistID("p"), music.PlayOptions{}); err != nil {
		t.Fatal(err)
	}
	awaitPlaybackObject(t, s, track.URI, "good")
	if _, err := s.PlayEntity(ctx, music.PLAYLIST, playbackPlaylistID("p"), music.PlayOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.Close(); err != nil {
		t.Fatal(err)
	}
	bad := track
	bad.Title = "uncommitted"
	bad.MetadataCheckedAt = time.Now()
	engine.mu.Lock()
	engine.observed = bad
	engine.mu.Unlock()
	engine.mu.Lock()
	engine.state.Ended = true
	engine.state.Playing = false
	engine.mu.Unlock()
	if err := s.Action(ctx, music.Action{Kind: "resume"}); err != nil {
		t.Fatal(err)
	}
	snapshot := s.Snapshot()
	if snapshot.Details == nil || snapshot.Details.Track.Title != "good" {
		t.Fatalf("failed write changed memory: %+v", snapshot.Details)
	}
}
