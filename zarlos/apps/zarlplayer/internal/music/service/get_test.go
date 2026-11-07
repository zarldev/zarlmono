package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestGetAlbumMemoryLocalAndProvider(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	fixture := externalAlbumFixture()
	fixture.Label = "Actual label"
	fixture.FetchedAt = time.Now()
	fixture.NextCheck = time.Now().Add(time.Hour)
	if err := f.store.Put(ctx, "a", fixture); err != nil {
		t.Fatal(err)
	}
	f.engine.resolve = func(context.Context, string) (music.Playlist, error) {
		t.Error("unexpected provider call")
		return music.Playlist{}, nil
	}
	q := music.Query{Parts: music.Metadata | music.Tracks}
	first, err := f.Get(ctx, music.ALBUM, externalAlbum, q)
	if err != nil || first.State.Layer != music.Local {
		t.Fatalf("local: %+v %v", first, err)
	}
	first.Value.(music.Album).Tracks[0].Title = "changed"
	second, err := f.Get(ctx, music.ALBUM, externalAlbum, q)
	if err != nil || second.State.Layer != music.Memory || second.Value.(music.Album).Tracks[0].Title != "First" || f.engine.calls.Load() != 0 {
		t.Fatalf("memory: %+v %v", second, err)
	}
	if _, err := f.Get(ctx, music.Kind("unknown"), externalAlbum, q); !errors.Is(err, music.ErrUnsupported) {
		t.Fatalf("other kind: %v", err)
	}
	if _, err := f.Get(ctx, music.ALBUM, "short", q); !errors.Is(err, music.ErrInvalidRef) {
		t.Fatalf("invalid ref: %v", err)
	}
}

func TestGetAlbumMissingTracksNotEmpty(t *testing.T) {
	f := newServiceFixture(t)
	// A metadata-only local miss has no claim to an empty tracks projection.
	_, err := f.Get(t.Context(), music.ALBUM, externalAlbum, music.Query{Policy: music.LocalOnly, Parts: music.Tracks})
	if err == nil {
		t.Fatal("missing tracks reported complete")
	}
}
