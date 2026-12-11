package ui_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestLyricsPaneDistinguishesSourceTimeoutFromHTTPResponse(t *testing.T) {
	for _, tc := range []struct{ kind, want string }{{"timeout", "lyrics request timed out"}, {"transport", "lyrics request failed"}} {
		t.Run(tc.kind, func(t *testing.T) {
			d, s := lyricsComponentSession(t, music.LyricsComponent{State: music.Unavailable, Problem: &music.Problem{Category: tc.kind, Provenance: "lrclib", Status: "private details must not render"}}, nil)
			awaitLyricsView(t, d, tc.want)
			text := d.view()
			if strings.Contains(text, "HTTP") || strings.Contains(text, "private") {
				t.Fatalf("status-less error misrepresented: %q", text)
			}
			before := len(s.requests(music.TRACK, "spotify:track:a"))
			d.key("f")
			d.has(tc.want)
			if got := len(s.requests(music.TRACK, "spotify:track:a")); got != before {
				t.Fatalf("F4 retried provider: %d", got-before)
			}
		})
	}
}
