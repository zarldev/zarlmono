package service_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

type revalidateEngine struct {
	*fixtureEngine
	calls   int
	failure error
}

func (e *revalidateEngine) FetchTrackMetadata(_ context.Context, uris []string) ([]music.Track, error) {
	e.calls++
	if e.failure != nil {
		return nil, e.failure
	}
	return []music.Track{{URI: uris[0], Title: "new", Album: "new album", Label: "new label", ImageURL: "https://i.scdn.co/image/new", Artists: []music.Artist{{URI: "spotify:artist:0123456789012345678901", Name: "New Artist"}}}}, nil
}

func TestGetTrackRevalidateFreshDurableAndFailure(t *testing.T) {
	ctx := t.Context()
	store, err := library.Open(filepath.Join(t.TempDir(), "tracks.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	uri := "spotify:track:0123456789012345678901"
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := store.PutTrackMetadata(ctx, "alice", []music.Track{{URI: uri, Title: "old", ImageURL: "https://i.scdn.co/image/old"}}, old); err != nil {
		t.Fatal(err)
	}
	engine := &revalidateEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "alice"}}}
	s := service.New(ctx, store, engine, t.TempDir(), "alice")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	local, err := s.Get(ctx, music.TRACK, uri, music.Query{Parts: music.Metadata})
	if err != nil || engine.calls != 0 || local.Value.(music.TrackDetails).Track.Title != "old" {
		t.Fatalf("local: %+v %v calls=%d", local, err, engine.calls)
	}
	fresh, err := s.Get(ctx, music.TRACK, uri, music.Query{Parts: music.Metadata, Policy: music.Revalidate})
	if err != nil || engine.calls != 1 {
		t.Fatalf("refresh: %+v %v calls=%d", fresh, err, engine.calls)
	}
	d := fresh.Value.(music.TrackDetails)
	if d.Track.Title != "new" || d.Album.Label != "new label" || d.Artwork.Ref.ID != "https://i.scdn.co/image/new" || len(d.Artists) != 1 || d.Artists[0].Name != "New Artist" || !fresh.State.VerifiedAt.After(old) || fresh.State.State != music.Ready {
		t.Fatalf("unrefreshed: %+v", fresh)
	}
	persisted, err := store.GetTrackMetadata(ctx, "alice", []string{uri})
	if err != nil || persisted[uri].Track.Title != "new" || !persisted[uri].CheckedAt.Equal(fresh.State.VerifiedAt) {
		t.Fatalf("durable: %+v %v", persisted, err)
	}
	engine.failure = &libraryauth.HTTPError{Status: 503, Operation: "Spotify Web API"}
	fallback, err := s.Get(ctx, music.TRACK, uri, music.Query{Parts: music.Metadata, Policy: music.Revalidate})
	if err != nil || engine.calls != 2 {
		t.Fatalf("fallback: %+v %v calls=%d", fallback, err, engine.calls)
	}
	if fallback.Value.(music.TrackDetails).Track.Title != "new" || fallback.State.State != music.Stale || fallback.State.RefreshProblem == nil || fallback.State.RefreshProblem.HTTPStatus != 503 || !fallback.State.VerifiedAt.Equal(fresh.State.VerifiedAt) {
		t.Fatalf("false freshness: %+v", fallback)
	}
	persisted, err = store.GetTrackMetadata(ctx, "alice", []string{uri})
	if err != nil || !persisted[uri].CheckedAt.Equal(fresh.State.VerifiedAt) {
		t.Fatalf("fallback restamped: %+v %v", persisted, err)
	}
}
