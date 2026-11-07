package service_test

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestGetArtistPageRetrievalLayer(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "db")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	access := &artistMigrationPageAccess{}
	s := service.New(ctx, store, &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
	if err := s.EnableSavedLibrary(access); err != nil {
		t.Fatal(err)
	}
	query := music.Query{Parts: music.Metadata | music.ArtistAlbumsPart}
	missing, err := s.Get(ctx, music.ARTIST, artistMigrationURI, music.Query{Policy: music.LocalOnly, Parts: query.Parts})
	if err == nil || missing.State.Parts&music.ArtistAlbumsPart != 0 || access.count() != 0 {
		t.Fatalf("local miss: %+v %v calls=%d", missing, err, access.count())
	}
	first, err := s.Get(ctx, music.ARTIST, artistMigrationURI, query)
	if err != nil || first.State.Layer != music.Provider || access.count() != 1 {
		t.Fatalf("provider miss: %+v %v calls=%d", first.State, err, access.count())
	}
	wire, err := json.Marshal(first.Value.(music.ArtistDetails).Albums)
	if err != nil || string(wire) == "" {
		t.Fatal(err)
	}
	var persisted map[string]any
	if err := json.Unmarshal(wire, &persisted); err != nil {
		t.Fatal(err)
	}
	if _, ok := persisted["RetrievedFrom"]; ok {
		t.Fatalf("ephemeral layer serialized: %s", wire)
	}
	second, err := s.Get(ctx, music.ARTIST, artistMigrationURI, query)
	if err != nil || second.State.Layer != music.Memory || access.count() != 1 {
		t.Fatalf("memo: %+v %v calls=%d", second.State, err, access.count())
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
	defer store.Close()
	access = &artistMigrationPageAccess{}
	s = service.New(ctx, store, &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
	defer func() { _ = s.Close() }()
	if err := s.EnableSavedLibrary(access); err != nil {
		t.Fatal(err)
	}
	local, err := s.Get(ctx, music.ARTIST, artistMigrationURI, query)
	if err != nil || local.State.Layer != music.Local || access.count() != 0 {
		t.Fatalf("durable: %+v %v calls=%d", local.State, err, access.count())
	}
	access.fail(&libraryauth.HTTPError{Status: 429, RetryAfter: time.Hour})
	fallback, err := s.Get(ctx, music.ARTIST, artistMigrationURI, music.Query{Policy: music.Revalidate, Parts: query.Parts})
	if err != nil || fallback.State.Layer != music.Local || fallback.State.RefreshProblem == nil || fallback.State.RefreshProblem.HTTPStatus != 429 || access.count() != 1 {
		t.Fatalf("429 fallback: %+v %v calls=%d", fallback.State, err, access.count())
	}
	// A fresh service has no memo, so LocalOnly must read the durable page.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = service.New(ctx, store, &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
	localOnly, err := s.Get(ctx, music.ARTIST, artistMigrationURI, music.Query{Policy: music.LocalOnly, Parts: query.Parts})
	if err != nil || localOnly.State.Layer != music.Local || access.count() != 1 {
		t.Fatalf("local only: %+v %v calls=%d", localOnly.State, err, access.count())
	}
}
