package service_test

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestGetTrackArtworkRequestedAndCached(t *testing.T) {
	testContext := t.Context()
	s := newServiceFixture(t)
	ctx := testContext
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	url := "https://i.scdn.co/image/track-artwork"
	if err := s.store.PutTrackMetadata(ctx, "a", []music.Track{{URI: uri, Title: "Known", ImageURL: url}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	png := testArtworkPNG(t)
	var calls atomic.Int32
	rt := artworkTransport(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Body: ioCloser{bytes.NewReader(png)}, Header: make(http.Header)}, nil
	})
	dir := t.TempDir()
	configureArtworkMigration(t, s.Service, dir, rt)
	metadata, err := s.Get(ctx, music.TRACK, uri, music.Query{Parts: music.Metadata})
	if err != nil || calls.Load() != 0 {
		t.Fatalf("metadata fetched artwork: %v calls=%d", err, calls.Load())
	}
	preview := metadata.Value.(music.TrackDetails).Artwork
	if preview.Ref.ID != url || preview.State != music.Pending || preview.Asset != nil {
		t.Fatalf("metadata component: %+v", preview)
	}
	q := music.Query{Parts: music.ArtworkPart}
	first, err := s.Get(ctx, music.TRACK, uri, q)
	if err != nil {
		t.Fatal(err)
	}
	component := first.Value.(music.TrackDetails).Artwork
	if first.State.Parts&music.ArtworkPart == 0 || component.State != music.Ready || component.Asset == nil || component.Asset.ID != url || component.Asset.Width != 2 || component.Asset.Height != 3 || !bytes.Equal(component.Asset.PNG, png) || component.CheckedAt.IsZero() || calls.Load() != 1 {
		t.Fatalf("requested artwork: %+v calls=%d", first, calls.Load())
	}
	component.Asset.PNG[0] ^= 0xff
	component.Asset.ID = "mutated"
	second, err := s.Get(ctx, music.TRACK, uri, q)
	if err != nil || second.State.Layer != music.Memory || !bytes.Equal(second.Value.(music.TrackDetails).Artwork.Asset.PNG, png) {
		t.Fatalf("memo artwork clone: %+v %v", second, err)
	}
	asset, err := s.Get(ctx, music.ARTWORK, url, music.Query{})
	if err != nil || !bytes.Equal(asset.Value.(music.Artwork).PNG, png) || calls.Load() != 1 {
		t.Fatalf("shared asset: %+v %v calls=%d", asset, err, calls.Load())
	}
	// A separate service can read the persisted asset without contacting the CDN.
	restarted := newServiceFixture(t)
	if err := restarted.store.PutTrackMetadata(ctx, "a", []music.Track{{URI: uri, Title: "Known", ImageURL: url}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	configureArtworkMigration(t, restarted.Service, dir, artworkTransport(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		t.Error("restart contacted CDN")
		return nil, context.Canceled
	}))
	local, err := restarted.Get(ctx, music.TRACK, uri, music.Query{Policy: music.LocalOnly, Parts: music.ArtworkPart})
	if err != nil || local.Value.(music.TrackDetails).Artwork.State != music.Ready || !bytes.Equal(local.Value.(music.TrackDetails).Artwork.Asset.PNG, png) || calls.Load() != 1 {
		t.Fatalf("restart local: %+v %v calls=%d", local, err, calls.Load())
	}
}

func TestGetTrackArtworkFailureAndLocalOnly(t *testing.T) {
	testContext := t.Context()
	s := newServiceFixture(t)
	ctx := testContext
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	url := "https://i.scdn.co/image/unavailable-track"
	if err := s.store.PutTrackMetadata(ctx, "a", []music.Track{{URI: uri, Title: "Known", ImageURL: url}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	configureArtworkMigration(t, s.Service, t.TempDir(), artworkTransport(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: ioCloser{bytes.NewReader(nil)}, Header: make(http.Header)}, nil
	}))
	local, err := s.Get(ctx, music.TRACK, uri, music.Query{Policy: music.LocalOnly, Parts: music.ArtworkPart})
	if err != nil || local.Value.(music.TrackDetails).Artwork.Problem.Category != "coverage" || calls.Load() != 0 {
		t.Fatalf("local-only miss: %+v %v calls=%d", local, err, calls.Load())
	}
	q := music.Query{Parts: music.ArtworkPart}
	result, err := s.Get(ctx, music.TRACK, uri, q)
	if err != nil {
		t.Fatal(err)
	}
	art := result.Value.(music.TrackDetails).Artwork
	if result.State.Parts&music.ArtworkPart == 0 || art.State != music.Unavailable || art.Asset != nil || art.Problem == nil || art.Problem.Category != "provider" || art.Problem.Provenance != "artwork" || strings.Contains(art.Problem.Status, url) || calls.Load() != 1 {
		t.Fatalf("negative artwork: %+v calls=%d", result, calls.Load())
	}
	art.Problem.Category = "mutated"
	again, err := s.Get(ctx, music.TRACK, uri, q)
	if err != nil || again.Value.(music.TrackDetails).Artwork.Problem.Category != "provider" || calls.Load() != 1 {
		t.Fatalf("negative memo clone: %+v %v calls=%d", again, err, calls.Load())
	}
}
