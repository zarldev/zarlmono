package ui_test

import (
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func lyricsComponentSession(t *testing.T, component music.LyricsComponent, updated <-chan struct{}) (*driver, *retrievalUIService) {
	t.Helper()
	s := &retrievalUIService{driverService: driverService{playback: music.Playback{Ready: true, Playing: true, Account: "one", Track: music.Track{URI: "spotify:track:a", Title: "still playing"}}}}
	s.set(music.TRACK, "spotify:track:a", music.Result{Value: music.TrackDetails{Track: s.playback.Track, Lyrics: component}, State: music.ReadState{State: music.Ready, Parts: music.Metadata | music.LyricsPart}, Updated: updated})
	d := publicSession(t, s)
	d.key("y")
	return d, s
}
func awaitLyricsView(t *testing.T, d *driver, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		d.pulse()
		if strings.Contains(d.view(), want) {
			return
		}
	}
	t.Fatalf("missing %q in lyrics view:\n%s", want, d.view())
}
func TestLyricsComponentUnavailableAndStale(t *testing.T) {
	retry := time.Now().Add(time.Hour)
	problem := &music.Problem{Category: "transient", HTTPStatus: 503, RetryAt: retry, Operation: "lyrics fetch"}
	for _, tc := range []struct {
		name      string
		component music.LyricsComponent
		want      string
		absent    string
	}{
		{"unavailable", music.LyricsComponent{State: music.Unavailable, Problem: problem, RetryAt: retry}, "lyrics fetch · 503", "lyrics unavailable (HTTP 503)"},
		{"stale", music.LyricsComponent{State: music.Stale, Problem: problem, Document: music.Lyrics{Cached: true, Source: "internal", RefreshError: "secret", Lines: []music.LyricLine{{Text: "cached verse"}}}}, "lyrics fetch · 503", "cached verse"},
		{"not found", music.LyricsComponent{State: music.Unavailable}, "no lyrics available", ""},
		{"instrumental", music.LyricsComponent{State: music.Ready, Document: music.Lyrics{Instrumental: true}}, "instrumental", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, s := lyricsComponentSession(t, tc.component, nil)
			awaitLyricsView(t, d, tc.want)
			view := d.view()
			if tc.absent != "" && strings.Contains(view, tc.absent) {
				t.Fatalf("lyrics pane leaked %q: %q", tc.absent, view)
			}
			if strings.Contains(view, "secret") || strings.Contains(view, "internal") {
				t.Fatalf("provider details leaked: %q", view)
			}
			if tc.name == "unavailable" && (strings.Contains(view, "no lyrics available") || !s.playback.Playing || s.playback.Track.Title != "still playing") {
				t.Fatalf("diagnostic/playback lost: %q", view)
			}
			before := len(s.requests(music.TRACK, "spotify:track:a"))
			for range 30 {
				d.pulse()
			}
			if got := len(s.requests(music.TRACK, "spotify:track:a")); got != before {
				t.Fatalf("tick refetched %d times", got-before)
			}
		})
	}
}
func TestLyricsComponentPendingNotificationAndIdentity(t *testing.T) {
	updated := make(chan struct{})
	pending := music.LyricsComponent{State: music.Pending, Document: music.Lyrics{Cached: true, Lines: []music.LyricLine{{Text: "cached text"}}}}
	d, s := lyricsComponentSession(t, pending, updated)
	awaitLyricsView(t, d, "cached text")
	fresh := music.LyricsComponent{State: music.Ready, Document: music.Lyrics{Lines: []music.LyricLine{{Text: "fresh text"}}}}
	s.set(music.TRACK, "spotify:track:a", music.Result{Value: music.TrackDetails{Track: s.playback.Track, Lyrics: fresh}, State: music.ReadState{State: music.Ready, Parts: music.Metadata | music.LyricsPart}})
	close(updated)
	awaitLyricsView(t, d, "fresh text")
	if got := len(s.requests(music.TRACK, "spotify:track:a")); got != 2 {
		t.Fatalf("notification requests=%d", got)
	}
	// A different account must not inherit the old account's document.
	s.playback.Account = "other"
	d.pulse()
	if strings.Contains(d.view(), "fresh text") {
		t.Fatal("cross-account lyrics rendered")
	}
}
func TestLyricsComponentClosedPendingNotificationDoesNotSpin(t *testing.T) {
	updated := make(chan struct{})
	close(updated)
	pending := music.LyricsComponent{State: music.Pending}
	d, s := lyricsComponentSession(t, pending, updated)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(s.requests(music.TRACK, "spotify:track:a")) < 2 {
		d.pulse()
	}
	if got := len(s.requests(music.TRACK, "spotify:track:a")); got != 2 {
		t.Fatalf("closed notification requests=%d", got)
	}
	for range 30 {
		d.pulse()
	}
	if got := len(s.requests(music.TRACK, "spotify:track:a")); got != 2 {
		t.Fatalf("busy loop requests=%d", got)
	}
}
