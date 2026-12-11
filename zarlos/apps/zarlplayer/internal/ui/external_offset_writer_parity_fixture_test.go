package ui_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// offsetAction selects the public settings menu entry (earlier=6, later=7, reset=8).
func offsetAction(d *driver, index int) {
	d.key("m")
	d.key("end")
	for i := index; i < 10; i++ {
		d.key("up")
	}
	d.key("enter")
	d.key("esc")
}
func offsetMenu(d *driver) string {
	d.key("m")
	d.key("end")
	d.key("up")
	d.key("up")
	d.key("up") // The catalog search entry follows Error details in the menu.
	text := d.view()
	d.key("esc")
	return text
}

// liveOffsetColors decodes lyric foregrounds from the actual public ANSI view.
func liveOffsetColors(t *testing.T, d *driver) [3]any {
	t.Helper()
	rows, cells := lyricParityRows(t, d, 80, 30)
	var colors [3]any
	for i, word := range []string{"first", "second", "third"} {
		for y, row := range rows {
			if !strings.Contains(row, word) {
				continue
			}
			for x := range 80 {
				cell := cells.CellAt(x, y)
				if cell != nil && cell.Content == word[:1] {
					colors[i] = cell.Style.Fg
					break
				}
			}
		}
		if colors[i] == nil {
			t.Fatalf("missing lyric %q in ANSI view: %s", word, d.view())
		}
	}
	return colors
}

func liveLyricsOffsetKeys(t *testing.T) {
	for _, overlay := range []string{"", "art"} {
		t.Run(overlay, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := &lyricsPlaybackService{playback: music.Playback{Ready: true, Playing: true, Account: "one", Track: music.Track{URI: "spotify:track:a"}, PositionMS: 1550}, document: music.Lyrics{Synced: true, Lines: []music.LyricLine{{StartMS: 1000, EndMS: 1500, Text: "first"}, {StartMS: 1500, EndMS: 2000, Text: "second"}, {StartMS: 2000, Text: "third"}}}, source: "lrclib"}
				d := newLyricsSessionDriver(t, s, 80, 30)
				d.key("y")
				waitLyricsView(t, d, "second")
				if overlay == "art" {
					d.key("f")
				}
				baseline := liveOffsetColors(t, d)
				offsetAction(d, 7)
				delayed := liveOffsetColors(t, d)
				if !reflect.DeepEqual(baseline[0], baseline[2]) || reflect.DeepEqual(baseline[0], delayed[0]) || !reflect.DeepEqual(baseline[2], delayed[2]) || !strings.Contains(offsetMenu(d), "current +100ms") {
					t.Fatalf("delay did not immediately shift highlighted cells: before=%v after=%v", baseline, delayed)
				}
				d.pulse()
				if got := liveOffsetColors(t, d); !reflect.DeepEqual(got, delayed) {
					t.Fatalf("tick lost highlight: got=%v want=%v", got, delayed)
				}
				offsetAction(d, 6)
				if got := liveOffsetColors(t, d); !reflect.DeepEqual(got, baseline) || !strings.Contains(offsetMenu(d), "current +0ms") {
					t.Fatalf("advance did not restore highlight: got=%v want=%v", got, baseline)
				}
				offsetAction(d, 6)
				if got := liveOffsetColors(t, d); !reflect.DeepEqual(got, baseline) || !strings.Contains(offsetMenu(d), "current -100ms") {
					t.Fatalf("advance changed highlight unexpectedly: got=%v", got)
				}
				p := s.Snapshot()
				p.Playing = false
				s.playing(p)
				d.pulse()
				offsetAction(d, 8)
				if got := liveOffsetColors(t, d); !reflect.DeepEqual(got, baseline) || !strings.Contains(offsetMenu(d), "current +0ms") {
					t.Fatalf("paused reset failed: got=%v", got)
				}
				if s.Snapshot().PositionMS != 1550 || s.document.Lines[1].StartMS != 1500 {
					t.Fatal("presentation changed timestamps or playback")
				}
			})
		})
	}
}
func unsyncedLyricsAdjustment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &lyricsPlaybackService{playback: music.Playback{Ready: true, Account: "one", Track: music.Track{URI: "spotify:track:a"}, PositionMS: 1550}, document: music.Lyrics{Lines: []music.LyricLine{{Text: "plain lyric"}}}, source: "lrclib"}
		d := newLyricsSessionDriver(t, s, 80, 30)
		d.key("y")
		waitLyricsView(t, d, "plain lyric")
		if !strings.Contains(offsetMenu(d), "synchronized lyrics required") {
			t.Fatalf("missing disabled timing reason: %s", offsetMenu(d))
		}
		offsetAction(d, 7)
		if len(s.writesSnapshot()) != 0 || strings.Contains(offsetMenu(d), "current +100ms") {
			t.Fatal("unsynced adjustment falsely effective")
		}
	})
}

// blockedOffsetService holds a real setter call while subsequent public key
// actions enqueue newer values; every observed write retains its context.
type blockedOffsetService struct {
	lyricsPlaybackService
	entered  chan lyricsTimingWrite
	release  chan struct{}
	contexts chan error
}

func (s *blockedOffsetService) SetLyricsOffsetForAccount(ctx context.Context, account, uri, source string, offset int64) error {
	write := lyricsTimingWrite{account, uri, source, offset}
	s.entered <- write
	<-s.release
	s.contexts <- ctx.Err()
	return nil
}

func blockedOffsetDriver(t *testing.T, s *blockedOffsetService) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	d := &driver{t: t, model: session}
	batch, ok := session.Init()().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing library load")
	}
	d.send(batch[0]())
	d.resize(90, 30)
	d.pulse()
	return d
}
