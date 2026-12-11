package service_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestArtistChoicesRepairsLegacyRowThroughGet(t *testing.T) {
	ctx := t.Context()
	store, err := library.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := store.PutTrackMetadata(ctx, "a", []music.Track{{URI: choiceTrack, Title: "legacy"}}, old); err != nil {
		t.Fatal(err)
	}
	engine := &artistMigrationEngine{response: music.Track{URI: choiceTrack, Title: "provider", Artists: []music.Artist{{URI: choiceArtist, Name: "Actual"}}}}
	setArtistMigrationState(engine, music.Playback{Ready: true, Account: "a"})
	s := service.New(ctx, store, engine, t.TempDir(), "a")
	choices, err := s.ArtistChoices(ctx, music.Track{URI: choiceTrack, Artists: []music.Artist{{URI: "spotify:artist:abcdefghijklmnopqrstuv", Name: "Poison"}}})
	calls, _ := engine.choiceSnapshot()
	if err != nil || len(choices) != 1 || choices[0].URI != choiceArtist || calls != 1 {
		t.Fatalf("repair: %+v %v provider calls=%d", choices, err, calls)
	}
	records, err := store.GetTrackMetadata(ctx, "a", []string{choiceTrack})
	if err != nil || records[choiceTrack].Track.Title != "provider" || !records[choiceTrack].CheckedAt.After(old) {
		t.Fatalf("Get did not persist actual metadata: %+v %v", records, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	engine2 := &artistMigrationEngine{}
	reopened := service.New(ctx, store, engine2, t.TempDir(), "a")
	t.Cleanup(func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	})
	choices, err = reopened.ArtistChoices(ctx, music.Track{URI: choiceTrack})
	calls, _ = engine2.choiceSnapshot()
	if err != nil || len(choices) != 1 || choices[0].URI != choiceArtist || calls != 0 {
		t.Fatalf("offline cached repair: %+v %v provider calls=%d", choices, err, calls)
	}
}

func TestArtistChoicesDoesNotTrustSelectedOrRestampUnrepairedRow(t *testing.T) {
	ctx := t.Context()
	store, err := library.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := store.PutTrackMetadata(ctx, "a", []music.Track{{URI: choiceTrack, Title: "legacy"}}, old); err != nil {
		t.Fatal(err)
	}
	engine := &artistMigrationEngine{}
	s := service.New(ctx, store, engine, t.TempDir(), "a")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	selected := music.Track{URI: choiceTrack, Artists: []music.Artist{{URI: choiceArtist, Name: "Unverified"}}}
	choices, err := s.ArtistChoices(ctx, selected)
	calls, _ := engine.choiceSnapshot()
	if !errors.Is(err, service.ErrArtistChoicesUnavailable) || len(choices) != 0 || calls != 0 {
		t.Fatalf("offline legacy: %+v %v calls=%d", choices, err, calls)
	}
	records, err := store.GetTrackMetadata(ctx, "a", []string{choiceTrack})
	if err != nil || !records[choiceTrack].CheckedAt.Equal(old) {
		t.Fatalf("unrepaired row restamped: %+v %v", records, err)
	}
	if _, err := s.ArtistChoices(ctx, music.Track{URI: "spotify:track:bad"}); err == nil {
		t.Fatal("accepted invalid URI")
	}
	setArtistMigrationState(engine, music.Playback{Ready: true, Account: "b"})
	choices, err = s.ArtistChoices(ctx, selected)
	calls, _ = engine.choiceSnapshot()
	if err == nil || len(choices) != 0 || calls != 0 {
		t.Fatalf("cross-account read: %+v %v calls=%d", choices, err, calls)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	choices, err = s.ArtistChoices(ctx, selected)
	calls, _ = engine.choiceSnapshot()
	if err == nil || len(choices) != 0 || calls != 0 {
		t.Fatalf("closed read: %+v %v calls=%d", choices, err, calls)
	}
}
