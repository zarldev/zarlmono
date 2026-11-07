package ui_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func manualLyricsDriver(t *testing.T, synced bool) (*driver, *lyricsPlaybackService) {
	t.Helper()
	lines := make([]music.LyricLine, 60)
	for i := range lines {
		lines[i] = music.LyricLine{StartMS: int64(i) * 1000, Text: fmt.Sprintf("verse %02d", i)}
	}
	s := &lyricsPlaybackService{playback: music.Playback{Ready: true, Playing: true, Account: "manual", Track: music.Track{URI: "spotify:track:manual"}}, document: music.Lyrics{Synced: synced, Lines: lines}, source: "lrclib"}
	d := newLyricsSessionDriver(t, s, 90, 30)
	d.key("y")
	waitLyricsView(t, d, "verse 00")
	return d, s
}
func wheel(d *driver, x, y int) { d.send(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown}) }
func firstVerse(d *driver) string {
	text := d.view()
	i := strings.Index(text, "verse ")
	if i < 0 || len(text) < i+8 {
		return ""
	}
	return text[i : i+8]
}

func TestManualLyricsScrollAndResume(t *testing.T) {
	for _, synced := range []bool{false, true} {
		t.Run(strconv.FormatBool(synced), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d, s := manualLyricsDriver(t, synced)
				wheel(d, 65, 2)
				if !strings.Contains(d.view(), "verse 03") {
					t.Fatalf("wheel first=%q: %s", firstVerse(d), d.view())
				}
				p := s.Snapshot()
				p.PositionMS = 45000
				s.playing(p)
				d.pulse()
				if !strings.Contains(d.view(), "verse 03") || strings.Contains(d.view(), "verse 45") {
					t.Fatal("manual pane did not remain at verse 03")
				}
				d.key("ctrl+g")
				if synced && !strings.Contains(d.view(), "verse 45") {
					t.Fatal("timed follow not restored")
				}
				if synced {
					p.PositionMS = 52000
					s.playing(p)
					d.pulse()
					if !strings.Contains(d.view(), "verse 52") {
						t.Fatal("follow stalled")
					}
				}
				d.key("pgdown")
				if firstVerse(d) == "verse 03" {
					t.Fatalf("page key did not scroll: %s", d.view())
				}
				for range 100 {
					d.key("pgdown")
				}
				if !strings.Contains(d.view(), "verse 59") {
					t.Fatal("last page not reached")
				}
				d.resize(90, 45)
				if !strings.Contains(d.view(), "verse 59") {
					t.Fatal("resize lost clamped end")
				}
				p.PositionMS = 0
				p.Track.URI = "spotify:track:new"
				s.playing(p)
				d.pulse()
				waitLyricsView(t, d, "verse 00")
				if strings.Contains(d.view(), "verse 59") {
					t.Fatal("track switch retained manual offset")
				}
			})
		})
	}
}

func TestLyricsWheelRoutingAndInputIsolation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d, _ := manualLyricsDriver(t, true)
		for _, xy := range [][2]int{{0, 2}, {90, 2}, {65, 29}} {
			wheel(d, xy[0], xy[1])
		}
		if firstVerse(d) != "verse 00" {
			t.Fatal("outside wheel altered lyrics")
		}
		d.key("y") // both-pane layout
		wheel(d, 85, 2)
		if firstVerse(d) != "verse 00" {
			t.Fatal("spectrum wheel intercepted")
		}
		wheel(d, 55, 2)
		if firstVerse(d) != "verse 03" {
			t.Fatal("lyrics wheel did not route")
		}
		d.send(tea.MouseWheelMsg{X: 55, Y: 2, Button: tea.MouseWheelUp})
		if firstVerse(d) != "verse 00" {
			t.Fatalf("up wheel did not route: %q", firstVerse(d))
		}
		d.send(tea.MouseWheelMsg{X: 55, Y: 2}) // A non-wheel button cannot scroll.
		if firstVerse(d) != "verse 00" {
			t.Fatal("non-wheel button scrolled lyrics")
		}
		wheel(d, 55, 2)
		if firstVerse(d) != "verse 03" {
			t.Fatal("down wheel did not restore manual offset")
		}
		d.key("ctrl+g")
		for _, overlay := range []string{"search", "menu", "help", "theme"} {
			switch overlay {
			case "search":
				d.key("/")
			case "menu":
				d.key("m")
			case "help":
				d.key("?")
			case "theme":
				d.key("t")
			}
			wheel(d, 55, 2)
			d.key("pgdown")
			d.key("ctrl+g")
			d.key("esc")
			if strings.Contains(d.view(), "verse 06") {
				t.Fatalf("overlay %s intercepted lyrics", overlay)
			}
		}
		d.key("f")
		wheel(d, 30, 24)
		if firstVerse(d) != "verse 03" {
			t.Fatalf("fullscreen wheel first=%q: %s", firstVerse(d), d.view())
		}
		d.key("y")
		wheel(d, 45, 15)
		if strings.Contains(d.view(), "verse 06") {
			t.Fatal("hidden lyrics intercepted wheel")
		}
	})
}

func TestLyricsResourceRefreshResetsManualOnlyOnChange(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*music.Lyrics)
		want   string
	}{
		{"same document", func(*music.Lyrics) {}, "verse 12"},
		{"changed line", func(doc *music.Lyrics) { doc.Lines[3].Text = "updated" }, "verse 00"},
		{"changed source", func(doc *music.Lyrics) { doc.Source = "other" }, "verse 00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				lines := make([]music.LyricLine, 60)
				for i := range lines {
					lines[i] = music.LyricLine{StartMS: int64(i) * 1000, Text: fmt.Sprintf("verse %02d", i)}
				}
				base := &lyricsPlaybackService{playback: music.Playback{Ready: true, Playing: true, Account: "manual", Track: music.Track{URI: "spotify:track:manual"}}, source: "lrclib"}
				s := &manualRefreshService{lyricsPlaybackService: base, doc: music.Lyrics{Synced: true, Source: "lrclib", Lines: lines}, updated: make(chan struct{})}
				d := newManualRefreshDriver(t, s)
				d.key("y")
				synctest.Wait()
				d.pulse()
				if s.readCount() != 1 || firstVerse(d) != "verse 00" {
					t.Fatalf("initial resource: reads=%d first=%q", s.readCount(), firstVerse(d))
				}
				for range 4 {
					wheel(d, 65, 2)
				}
				if firstVerse(d) != "verse 12" {
					t.Fatalf("manual position missing: %q", firstVerse(d))
				}
				p := s.Snapshot()
				p.PositionMS = 45000
				s.playing(p)
				d.pulse()
				if firstVerse(d) != "verse 12" {
					t.Fatalf("timed playback lost manual position: %q", firstVerse(d))
				}
				p.PositionMS = 0
				s.playing(p)
				d.pulse()
				if firstVerse(d) != "verse 12" {
					t.Fatal("manual scroll did not survive seek before refresh")
				}
				s.refresh(tc.change)
				synctest.Wait()
				d.pulse()
				if s.readCount() != 2 || firstVerse(d) != tc.want || s.Snapshot().Track.URI != "spotify:track:manual" {
					t.Fatalf("same-URI refresh: reads=%d first=%q want=%q playback=%q", s.readCount(), firstVerse(d), tc.want, s.Snapshot().Track.URI)
				}
				if tc.want == "verse 00" {
					p.PositionMS = 45000
					s.playing(p)
					d.pulse()
					if !strings.Contains(d.view(), "verse 45") {
						t.Fatal("changed resource did not resume timed follow")
					}
				}
			})
		})
	}
	t.Run("account identity and stale generation", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			lines := make([]music.LyricLine, 60)
			for i := range lines {
				lines[i] = music.LyricLine{StartMS: int64(i) * 1000, Text: fmt.Sprintf("verse %02d", i)}
			}
			base := &lyricsPlaybackService{playback: music.Playback{Ready: true, Playing: true, Account: "manual", Track: music.Track{URI: "spotify:track:manual"}}, source: "lrclib"}
			s := &manualRefreshService{lyricsPlaybackService: base, doc: music.Lyrics{Synced: true, Source: "lrclib", Lines: lines}, updated: make(chan struct{})}
			d := newManualRefreshDriver(t, s)
			d.key("y")
			synctest.Wait()
			d.pulse()
			for range 4 {
				wheel(d, 65, 2)
			}
			if firstVerse(d) != "verse 12" {
				t.Fatal("manual position missing before account switch")
			}
			s.mu.Lock()
			old := s.updated
			s.updated = make(chan struct{})
			s.doc.Lines[0].Text = "new account verse"
			s.mu.Unlock()
			p := s.Snapshot()
			p.Account = "other account"
			s.playing(p)
			d.pulse()
			synctest.Wait()
			d.pulse()
			if s.readCount() != 2 || !strings.Contains(d.view(), "new account verse") || firstVerse(d) == "verse 12" {
				t.Fatalf("same-URI account transition: reads=%d view=%s", s.readCount(), d.view())
			}
			close(old) // Notification from the superseded account/generation.
			synctest.Wait()
			d.pulse()
			if s.readCount() != 2 || !strings.Contains(d.view(), "new account verse") || s.Snapshot().Track.URI != "spotify:track:manual" {
				t.Fatalf("stale generation replaced new account resource: reads=%d view=%s", s.readCount(), d.view())
			}
		})
	})
}
