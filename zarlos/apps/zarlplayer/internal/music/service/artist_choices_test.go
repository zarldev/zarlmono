package service_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestArtistChoicesDurableAndKnown(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "library.sqlite")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	engine := &artistMigrationEngine{response: music.Track{URI: choiceTrack, Title: "Real title", Album: "Real album", Label: "Real label", Artists: []music.Artist{{URI: choiceArtist, Name: "One"}, {URI: choiceArtist, Name: "Repeat"}, {URI: "spotify:artist:bad", Name: "Invalid"}}}}
	setArtistMigrationState(engine, music.Playback{Ready: true, Account: "a"})
	s := service.New(ctx, store, engine, dir, "a")
	choices, err := s.ArtistChoices(ctx, music.Track{URI: choiceTrack, Artist: "Untrusted name"})
	calls, gotURI := engine.choiceSnapshot()
	if err != nil || len(choices) != 1 || choices[0].Name != "One" || calls != 1 || gotURI != choiceTrack {
		t.Fatalf("choices: %+v %v calls=%d uri=%s", choices, err, calls, gotURI)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	offline := &artistMigrationEngine{}
	reopened := service.New(ctx, store, offline, dir, "a")
	t.Cleanup(func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	})
	choices, err = reopened.ArtistChoices(ctx, music.Track{URI: choiceTrack})
	calls, _ = offline.choiceSnapshot()
	if err != nil || len(choices) != 1 || choices[0].URI != choiceArtist || choices[0].Name != "One" || calls != 0 {
		t.Fatalf("durable: %+v %v calls=%d", choices, err, calls)
	}
	records, err := store.GetTrackMetadata(ctx, "a", []string{choiceTrack})
	if err != nil {
		t.Fatal(err)
	}
	if records[choiceTrack].Track.Title != "Real title" || records[choiceTrack].Track.Label != "Real label" || records[choiceTrack].Track.Album != "Real album" {
		t.Fatalf("lost full metadata: %+v", records[choiceTrack])
	}
	setArtistMigrationState(offline, music.Playback{Ready: true, Account: "b"})
	if _, err := reopened.ArtistChoices(ctx, music.Track{URI: choiceTrack}); err == nil {
		t.Fatal("cross-account ready engine accepted")
	}
}

func TestArtistChoicesKnownNoProviderAndCancellation(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	known := music.Track{URI: choiceTrack, Artists: []music.Artist{{URI: choiceArtist, Name: "One"}, {URI: choiceArtist, Name: "Duplicate"}}}
	if err := f.store.PutTrackMetadata(ctx, "a", []music.Track{known}, time.Now()); err != nil {
		t.Fatal(err)
	}
	result, err := f.ArtistChoices(ctx, music.Track{URI: choiceTrack, Artists: []music.Artist{{URI: "spotify:artist:abcdefghijklmnopqrstuv", Name: "Poison"}}})
	if err != nil || len(result) != 1 || result[0].Name != "One" {
		t.Fatalf("canonical known: %+v %v", result, err)
	}
	result[0].Name = "changed"
	again, err := f.ArtistChoices(ctx, music.Track{URI: choiceTrack})
	if err != nil || len(again) != 1 || again[0].Name != "One" {
		t.Fatalf("aliasing: %+v %v", again, err)
	}
	f.engine.mu.Lock()
	f.engine.state.Ready = false
	f.engine.mu.Unlock()
	if _, err := f.ArtistChoices(ctx, music.Track{URI: choiceTrack}); err != nil {
		t.Fatalf("offline cached credits: %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.ArtistChoices(canceled, known); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestArtistChoicesCloseJoinsFetch(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	store, err := library.Open(filepath.Join(dir, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	entered := make(chan struct{}, 1)
	engine := &artistMigrationEngine{await: make(chan struct{}), entered: entered}
	setArtistMigrationState(engine, music.Playback{Ready: true, Account: "a"})
	s := service.New(ctx, store, engine, dir, "a")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	done := make(chan error, 1)
	go func() { _, err := s.ArtistChoices(ctx, music.Track{URI: choiceTrack}); done <- err }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("no fetch")
	}
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("fetch cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("fetch did not stop")
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not join")
	}
}
