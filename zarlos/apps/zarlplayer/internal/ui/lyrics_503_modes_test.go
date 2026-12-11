package ui_test

import (
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestLyrics503SpectrumAndNoneAcrossLayouts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pcm    bool
		cached bool
	}{
		{"pcm", true, false}, {"cached", true, true}, {"no PCM", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			retry := time.Now().Add(time.Hour)
			document := music.Lyrics{}
			if tc.cached {
				document = music.Lyrics{Cached: true, Lines: []music.LyricLine{{Text: "cached verse"}}}
			}
			component := music.LyricsComponent{State: music.Unavailable, Problem: &music.Problem{HTTPStatus: 503, Operation: "lyrics", RetryAt: retry}, Document: document, RetryAt: retry}
			if tc.cached {
				component.State = music.Stale
			}
			d, s := lyricsComponentSession(t, component, nil)
			if tc.pcm {
				s.playback.Spectrum = []float64{1}
				d.pulse()
			}
			awaitLyricsView(t, d, "lyrics · 503")
			for _, size := range []struct{ w, h int }{{100, 30}, {40, 12}} {
				d.resize(size.w, size.h)
				for _, art := range []bool{false, true} {
					if art {
						d.key("f")
					}
					var lyricsView string
					for _, mode := range []string{"lyrics", "both"} {
						if mode == "both" {
							d.key("y")
						}
						view := d.view()
						if mode == "lyrics" {
							lyricsView = view
						} else if view != lyricsView {
							t.Fatalf("503 both must use the same full spectrum layout as lyrics: %q vs %q", lyricsView, view)
						}
						lines := strings.Split(view, "\n")
						footer := lines[len(lines)-1]
						if !strings.Contains(footer, "503") || strings.Contains(strings.Join(lines[:len(lines)-1], "\n"), "503") || strings.Contains(view, "cached verse") {
							t.Fatalf("%s %dx%d art=%t %s leaked 503/lyrics outside footer: %q", tc.name, size.w, size.h, art, mode, view)
						}
						audio := audioArea(lines, art)
						if tc.pcm && !strings.Contains(audio, "█") {
							t.Fatalf("missing PCM spectrum: %q", view)
						}
						if !tc.pcm && strings.Contains(audio, "█") {
							t.Fatalf("fabricated PCM spectrum: %q", view)
						}
					}
					d.key("y") // both → None
					before := len(s.requests(music.TRACK, "spotify:track:a"))
					for range 3 {
						d.pulse()
					}
					if got := len(s.requests(music.TRACK, "spotify:track:a")); got != before {
						t.Fatalf("None requested lyrics: %d -> %d", before, got)
					}
					if strings.Contains(audioArea(strings.Split(d.view(), "\n"), art), "█") {
						t.Fatalf("None rendered spectrum: %q", d.view())
					}
					d.key("y") // spectrum
					d.key("y") // lyrics; service cache still owns the same 503
					awaitLyricsView(t, d, "lyrics · 503")
					if art {
						d.key("f")
					}
				}
			}
		})
	}
}

// Exclude the playback progress bar, which uses the same block glyphs as PCM.
func audioArea(lines []string, art bool) string {
	if art {
		return strings.Join(lines[max(0, len(lines)-4):len(lines)-1], "\n")
	}
	return strings.Join(lines[:min(5, len(lines)-1)], "\n")
}
