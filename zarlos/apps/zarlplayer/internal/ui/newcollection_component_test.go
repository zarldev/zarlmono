package ui_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type remainingCollectionService struct {
	driverService
	result music.Result
}

func (s *remainingCollectionService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.COLLECTION {
		return s.result, nil
	}
	return s.driverService.Get(ctx, kind, id, q)
}

func TestCollectionPlaylistComponentProblemKeepsSavedColumns(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		state        music.State
	}{
		{"pending", "loading saved playlists…", music.Pending},
		{"failed", "saved playlists unavailable", music.Partial},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deadline := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			global := &music.Problem{HTTPStatus: 429, Operation: "saved artists", RetryAt: deadline, FromCooldown: true}
			component := &music.Problem{Status: tc.status, Operation: "saved playlists"}
			s := &remainingCollectionService{driverService: driverService{playback: music.Playback{Ready: true}}, result: music.Result{Value: music.CollectionDetails{PlaylistProblem: component, Collections: music.Collections{Artists: []music.SavedItem{{ID: "artist", Name: "Saved Artist"}}, ArtistState: "ready", AlbumState: "empty"}}, State: music.ReadState{State: tc.state, Parts: music.Metadata, RefreshProblem: global}}}
			d := remainingPagesDriver(t, s)
			d.has("Saved Artist", tc.status)
			if strings.Contains(d.view(), "saved artists unavailable") {
				t.Fatalf("component error lost priority: %s", d.view())
			}
			d.key("tab")
			d.key("enter")
			d.has("Saved Artist")
		})
	}
}
func TestCollectionArtistPendingDoesNotInventPlaylistLoading(t *testing.T) {
	for _, playlists := range [][]music.Playlist{nil, {{ID: "playlist", Name: "Saved Playlist"}}} {
		s := &remainingCollectionService{driverService: driverService{playback: music.Playback{Ready: true}}, result: music.Result{Value: music.CollectionDetails{Playlists: playlists, Collections: music.Collections{ArtistState: "loading", AlbumState: "ready"}}, State: music.ReadState{State: music.Pending, Parts: music.Metadata}}}
		d := remainingPagesDriver(t, s)
		want := "no saved playlists returned"
		if len(playlists) > 0 {
			want = "Saved Playlist"
		}
		d.has(want)
		if strings.Contains(d.view(), "loading saved playlists") {
			t.Fatalf("artist pending invented playlist loading: %s", d.view())
		}
	}
}
