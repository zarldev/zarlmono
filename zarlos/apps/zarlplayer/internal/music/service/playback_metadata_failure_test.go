package service_test

import (
	"path/filepath"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestPlaybackMetadataWriteFailureDoesNotFailAudio(t *testing.T) {
	testContext := t.Context()
	dir := t.TempDir()
	store, err := library.Open(filepath.Join(dir, "closed.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	engine := &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}
	s := service.New(testContext, store, engine, dir, "a")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Play(testContext, []music.Track{{URI: "spotify:track:id", ImageURL: "small"}}, 0); err != nil {
		t.Fatalf("SQL failure affected playback: %v", err)
	}
	if !engine.Snapshot().Playing {
		t.Fatal("audio stopped by failed metadata write")
	}
}
