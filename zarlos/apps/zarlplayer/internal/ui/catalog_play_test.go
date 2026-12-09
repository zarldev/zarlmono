package ui_test

import (
	"context"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type catalogPlayService struct {
	retrievalUIService
	uri     string
	options music.PlayOptions
}

func (s *catalogPlayService) PlayEntity(_ context.Context, kind music.Kind, uri string, options music.PlayOptions) (music.Playback, error) {
	s.uri = uri
	s.options = options
	return s.playback, nil
}
func TestCatalogSearchTrackPlaybackContext(t *testing.T) {
	s := &catalogPlayService{}
	catalogLocalMiss(&s.retrievalUIService)
	s.set(music.COLLECTION, music.CatalogSearchID, music.Result{Value: music.CatalogPage{
		Tracks: []music.Track{{URI: "spotify:track:first", Title: "First hit"}, {URI: "spotify:track:second", Title: "Second hit"}}, Complete: true, NextOffset: -1,
	}})
	d := retrievalSession(t, s)
	submitCatalog(d)
	d.key("tab")
	d.key("tab")
	d.key("j")
	d.key("enter")
	if s.uri != "spotify:track:second" || s.options.Index != 1 || len(s.options.Context) != 2 || s.options.Context[0].ID != "spotify:track:first" {
		t.Fatalf("play: %q %+v", s.uri, s.options)
	}
}
