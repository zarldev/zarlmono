package ui_test

import (
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestPlaylistGetRefreshProblemReachesFooterWithCachedTracks(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	id := "spotify:playlist:0123456789012345678901"
	problem := &music.Problem{HTTPStatus: 429, RetryAt: now.Add(2 * time.Hour), FromCooldown: true, Status: "secret provider detail"}
	p := music.Playlist{ID: id, Name: "Cached playlist", Cached: true, RefreshError: "refresh failed", Tracks: []music.Track{{URI: "spotify:track:0123456789012345678901", Title: "Saved song"}}}
	s := &retrievalUIService{driverService: driverService{library: []music.Playlist{{ID: id, Name: p.Name}}}}
	s.set(music.PLAYLIST, id, music.Result{Value: music.PlaylistDetails{Playlist: p}, State: music.ReadState{State: music.Stale, Parts: music.Metadata | music.Tracks, RefreshProblem: problem}})
	d := publicSession(t, s)
	d.key("enter")
	view := d.view()
	for _, part := range []string{"Saved song", "429", "retry 120m00s", "cooldown"} {
		if !strings.Contains(view, part) {
			t.Fatalf("missing %q: %s", part, view)
		}
	}
	if strings.Contains(view, problem.Status) {
		t.Fatalf("unsafe diagnostic: %s", view)
	}
	if len(s.requests(music.PLAYLIST, id)) != 1 {
		t.Fatalf("playlist Get count: %d", len(s.requests(music.PLAYLIST, id)))
	}
}
