package ui_test

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestPlaybackStartDoesNotInsertHeaderRows(t *testing.T) {
	for _, size := range [][2]int{{40, 14}, {80, 24}, {100, 30}, {160, 45}} {
		for _, page := range []string{"Library", "Artist", "Tracks", "Queue", "Saved Search"} {
			t.Run(fmt.Sprintf("%s/%dx%d", page, size[0], size[1]), func(t *testing.T) {
				idleWithClock(t, func(t *testing.T) {
					s := &idleService{driverService: driverService{library: idleList(20), playback: music.Playback{Ready: true, Volume: 99}}}
					d := idleFixture(t, s, size[0], size[1])
					idleNavigate(t, d, page)
					before := idleRows(d, size[0], size[1])
					heading := idleCellRow(before, "Row 001")
					for _, state := range []string{"playing", "paused", "stopped"} {
						p := music.Playback{Ready: true, Volume: 99, Playing: state == "playing", Track: music.Track{URI: "current", Title: "Loaded CASE", DurationMS: 60000}}
						if state == "stopped" {
							p.Track = music.Track{}
						}
						idleState(d, s, p)
						rows := idleRows(d, size[0], size[1])
						if got := idleCellRow(rows, "Row 001"); heading >= 0 && got != heading {
							t.Fatalf("%s moved row %d to %d", state, heading, got)
						}
						if state != "stopped" && !strings.Contains(strings.Join(rows, "\n"), "Loaded CASE") {
							t.Fatalf("%s lost metadata", state)
						}
						if idleCellRow(rows, "playlists") != idleCellRow(before, "playlists") && page == "Library" {
							t.Fatalf("%s shifted browser", state)
						}
					}
				})
			})
		}
	}
}

func TestIdleBrowsingKeepsHeaderRows(t *testing.T) {
	for _, page := range []string{"Library", "Artist", "Tracks", "Saved Search", "Queue"} {
		t.Run(page, func(t *testing.T) {
			idleWithClock(t, func(t *testing.T) {
				tracks := make([]music.Track, 50)
				for i := range tracks {
					tracks[i] = music.Track{URI: fmt.Sprintf("track-%d", i), Title: fmt.Sprintf("Row %03d", i)}
				}
				lists := idleList(50)
				lists[0].Name = "Row 000 Playlist CASE"
				lists[0].Tracks = tracks
				albums := make([]music.SavedItem, 50)
				for i := range albums {
					albums[i] = music.SavedItem{ID: fmt.Sprintf("album-%d", i), Name: fmt.Sprintf("Row %03d", i), ArtistIDs: []string{"artist"}}
				}
				s := &idleService{driverService: driverService{library: lists, collections: music.Collections{Artists: []music.SavedItem{{ID: "artist", Name: "Artist CASE"}}, Albums: albums, ArtistState: "ready", AlbumState: "ready"}, playback: music.Playback{Ready: true, Volume: 99, Queue: tracks}}}
				d := idleFixture(t, s, 100, 30)
				idleNavigate(t, d, page)
				// Fifty real rows and 35 public selection actions exercise scrolling, not private fields.
				for range 35 {
					d.key("j")
				}
				baseline := idleRows(d, 100, 30)
				selected := idleCellRow(baseline, "Row 035")
				if selected < 0 {
					t.Fatalf("%s: selection 35 not visible in rendered cells", page)
				}
				for _, state := range []string{"idle", "playing", "paused", "idle again"} {
					p := s.Snapshot()
					p.Track = music.Track{}
					p.Playing = false
					if state == "playing" || state == "paused" {
						p.Track = music.Track{URI: "loaded", Title: "Loaded CASE"}
						p.Playing = state == "playing"
					}
					idleState(d, s, p)
					rows := idleRows(d, 100, 30)
					if idleCellRow(rows, "Row 035") != selected {
						t.Fatalf("%s moved selected row", state)
					}
					if !strings.Contains(rows[29], "99% ●") {
						t.Fatalf("%s lost volume: %q", state, rows[29])
					}
					if state == "idle" || state == "idle again" {
						if !strings.Contains(strings.Join(rows[:12], "\n"), "zarlamp") {
							t.Fatalf("%s lost idle identity", state)
						}
					} else if !strings.Contains(strings.Join(rows[:12], "\n"), "Loaded CASE") {
						t.Fatalf("%s lost track", state)
					}
				}
				if page == "Tracks" {
					if !strings.Contains(strings.Join(baseline, "\n"), "Playlist CASE") {
						t.Fatal("playlist heading missing")
					}
				}
				d.key("v")
				if !strings.Contains(d.view(), "Row 035") {
					t.Fatal("preview toggle lost selected row")
				}
			})
		})
	}
}

func TestIdleLogoResponsiveToHeaderHeight(t *testing.T) {
	idleWithClock(t, func(t *testing.T) {
		s := &idleService{driverService: driverService{library: []music.Playlist{{ID: "one", Name: "Selected CASE"}}, playback: music.Playback{Ready: true}}}
		d := idleFixture(t, s, 200, 30)
		full := idleRows(d, 200, 30)
		assertOriginalLogoRows(t, full[1:10], 200)
		if !strings.Contains(strings.Join(full[12:], "\n"), "Selected CASE") {
			t.Fatal("logo covered browser")
		}
		for _, size := range [][2]int{{80, 24}, {40, 10}, {120, 16}} {
			d.resize(size[0], size[1])
			rows := idleRows(d, size[0], size[1])
			if !strings.Contains(strings.Join(rows[:min(12, size[1]-1)], "\n"), "zarlamp") {
				t.Fatalf("%v lost compact identity", size)
			}
			if size[0] == 40 && strings.Contains(strings.Join(rows, "\n"), `/\\`) {
				t.Fatal("tiny screen retained ASCII banner")
			}
		}
		d.key("v")
		if !strings.Contains(d.view(), "zarlamp") {
			t.Fatal("preview toggle changed header")
		}
	})
}

func TestIdleLibraryLogoBandAdjacentToPaneHeadings(t *testing.T) {
	idleWithClock(t, func(t *testing.T) {
		d := idleFixture(t, &idleService{}, 160, 45)
		rows := idleRows(d, 160, 45)
		if idleCellRow(rows, "playlists") != 12 || rows[11] != strings.Repeat("─", 160) {
			t.Fatalf("logo band not adjacent to headings: %q", rows[:14])
		}
		for i := range 12 {
			if ansi.StringWidth(rows[i]) != 160 {
				t.Fatalf("logo row %d width %d", i, ansi.StringWidth(rows[i]))
			}
		}
		if !strings.Contains(strings.Join(rows[:11], "\n"), `/\\`) || !strings.Contains(rows[12], "artists") || !strings.Contains(rows[12], "albums") || strings.Contains(rows[12], "library") || strings.Contains(rows[13], "library") {
			t.Fatal("full ASCII logo or pane headings missing")
		}
	})
}

func TestIdleClearsOnlyMainGraphicsAndRetainsCachedArtwork(t *testing.T) {
	idleWithClock(t, func(t *testing.T) {
		pixels := swapPNG(37)
		track := swapTrack(swapOld, "Loaded CASE", "idle-cover")
		s := &idleService{driverService: driverService{playback: music.Playback{Ready: true, Playing: true, Track: track}}}
		// The public Get path supplies actual cached artwork to the session's header worker.
		art := &idleArtworkService{idleService: s, track: track, pixels: pixels}
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		d, out, g := idleArtworkFixture(t, art)
		idlePulse(d)
		synctest.Wait()
		idlePulse(d)
		d.model.View()
		g.WriteString("\x1b[?1049h")
		initial := out.String()
		if !strings.Contains(initial, "a=") {
			t.Fatal("main artwork was never published")
		}
		out.Reset()
		s.setPlayback(music.Playback{Ready: true})
		idlePulse(d)
		d.model.View()
		g.WriteString("idle")
		idle := out.String()
		if !strings.Contains(idle, fmt.Sprintf("a=d,d=i,i=%d,p=1", ui.GraphicsImageID(pixels))) || strings.Contains(idle, "d=I") || strings.Contains(idle, "a=t,") {
			t.Fatalf("idle must detach main placement only: %q", idle)
		}
		out.Reset()
		s.setPlayback(music.Playback{Ready: true, Track: track})
		idlePulse(d)
		synctest.Wait()
		idlePulse(d)
		d.model.View()
		g.WriteString("loaded")
		resumed := out.String()
		if !strings.Contains(resumed, "a=p,i=") || strings.Contains(resumed, "a=t,") {
			t.Fatalf("cached image not reused: %q", resumed)
		}
		d.key("f")
		if !strings.Contains(d.view(), "Loaded CASE") {
			t.Fatal("fullscreen artwork semantics lost")
		}
	})
}

func TestIdleSmallScreenAndDisconnectedLyricsStatus(t *testing.T) {
	for h := 4; h <= 24; h++ {
		for _, w := range []int{1, 15, 16, 40, 80} {
			t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
				idleWithClock(t, func(t *testing.T) {
					d := idleFixture(t, &idleService{}, w, h)
					rows := idleRows(d, w, h)
					for i, row := range rows {
						if ansi.StringWidth(row) != w {
							t.Fatalf("row %d width %d != %d: %q", i, ansi.StringWidth(row), w, row)
						}
					}
					if !strings.HasSuffix(rows[h-1], "○") {
						t.Fatalf("disconnected indicator: %q", rows[h-1])
					}
				})
			})
		}
	}
	idleWithClock(t, func(t *testing.T) {
		s := &idleService{}
		d := idleFixture(t, s, 80, 24)
		d.key("y")
		rows := idleRows(d, 80, 24)
		if !strings.Contains(strings.Join(rows[:23], "\n"), "zarlamp") || !strings.HasSuffix(rows[23], "○") {
			t.Fatal("disconnected lyrics idle state lost")
		}
		idleState(d, s, music.Playback{Ready: true})
		rows = idleRows(d, 80, 24)
		if !strings.HasSuffix(rows[23], "0% ●") {
			t.Fatalf("connected footer: %q", rows[23])
		}
		idleState(d, s, music.Playback{})
		rows = idleRows(d, 80, 24)
		if !strings.HasSuffix(rows[23], "○") || strings.Contains(rows[23], "not connected") {
			t.Fatalf("disconnected footer: %q", rows[23])
		}
	})
}

func TestIdleFooterStatusSurvivesCompactResize(t *testing.T) {
	idleWithClock(t, func(t *testing.T) {
		d := idleFixture(t, &idleService{}, 80, 24)
		// A failed public action supplies a visible status without writing private fields.
		d.key("enter")
		for _, size := range [][2]int{{40, 14}, {16, 4}, {80, 24}} {
			d.resize(size[0], size[1])
			rows := idleRows(d, size[0], size[1])
			if !strings.HasSuffix(rows[size[1]-1], "○") {
				t.Fatalf("%v lost footer connection status", size)
			}
		}
	})
}

var _ = ui.NewGraphicsOutput
