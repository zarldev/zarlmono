package ui_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// lyricParityRows inspects the actual public View after decoding ANSI into cells.
func lyricParityRows(t *testing.T, d *driver, w, h int) ([]string, uv.ScreenBuffer) {
	t.Helper()
	b := galleryScreen(d.model.View().Content, w, h)
	rows := make([]string, h)
	for y := range h {
		var row strings.Builder
		occupied := 0
		for x := range w {
			c := b.CellAt(x, y)
			if c == nil || c.Width < 0 || c.Width > w-x {
				t.Fatalf("invalid cell at %d,%d: %+v", x, y, c)
			}
			if c.Width > 0 {
				occupied += c.Width
				row.WriteString(c.Content)
			}
		}
		if occupied > w {
			t.Fatalf("row %d occupies %d cells, width %d", y, occupied, w)
		}
		rows[y] = row.String()
	}
	return rows, b
}

func parityLyricsService(doc music.Lyrics) *lyricsPlaybackService {
	return &lyricsPlaybackService{playback: music.Playback{Ready: true, Playing: true, Account: "parity", Track: music.Track{URI: "spotify:track:a"}}, document: doc}
}

func TestLyricsRenderingBoundsAndStates(t *testing.T) {
	doc := music.Lyrics{Synced: true, Provider: "Spotify", Lines: []music.LyricLine{{StartMS: 100, EndMS: 500, Text: "Before"}, {StartMS: 1000, EndMS: 2000, Text: "\x1b[31m東京 🌙 Really lengthy lyric text"}}}
	s := parityLyricsService(doc)
	d := newLyricsSessionDriver(t, s, 80, 12)
	d.key("y")
	waitLyricsView(t, d, "Before")
	highlights := map[int64][4]uint32{}
	for _, width := range []int{1, 2, 7, 20, 80, 120} {
		d.resize(width, 12)
		for _, pos := range []int64{0, 1200, 2500} {
			playback := s.Snapshot()
			playback.PositionMS = pos
			s.playing(playback)
			d.pulse()
			rows, _ := lyricParityRows(t, d, width, 12)
			if width == 80 && pos == 1200 && !strings.Contains(strings.Join(rows, " "), "東京 🌙") {
				t.Fatal("seek did not render current line")
			}
			if width == 80 {
				_, cells := lyricParityRows(t, d, width, 12)
				for y := range 12 {
					for x := range width {
						cell := cells.CellAt(x, y)
						if cell != nil && cell.Content == "東" && cell.Style.Fg != nil {
							r, g, b, a := cell.Style.Fg.RGBA()
							highlights[pos] = [4]uint32{r, g, b, a}
						}
					}
				}
			}
		}
	}
	if len(highlights) != 3 || highlights[0] == highlights[1200] || highlights[1200] == highlights[2500] || highlights[0] != highlights[2500] {
		t.Fatalf("timed line highlight: %v", highlights)
	}
	s.mu.Lock()
	s.document.Synced = false
	s.document.Provider = ""
	s.mu.Unlock()
	// A fresh identity requests the changed typed lyrics resource, not an injected model state.
	playback := s.Snapshot()
	playback.Track.URI = "spotify:track:b"
	s.playing(playback)
	d.resize(80, 12)
	d.pulse()
	waitLyricsView(t, d, "Before")
	rows, _ := lyricParityRows(t, d, 80, 12)
	if strings.Contains(strings.Join(rows, " "), "lyrics (unsynced)") || !strings.Contains(strings.Join(rows, " "), "Before") {
		t.Fatal("unsynced body or obsolete footer")
	}
	s.mu.Lock()
	s.document.Lines = nil
	s.mu.Unlock()
	playback.Track.URI = "spotify:track:c"
	s.playing(playback)
	d.pulse()
	waitLyricsView(t, d, "no lyrics available")
	rows, _ = lyricParityRows(t, d, 80, 12)
	if !strings.Contains(strings.Join(rows, " "), "no lyrics available") {
		t.Fatal("empty document")
	}
	// HTTP and arbitrary errors are observed through the real loader and rendered status.
	d.resize(120, 12)
	for _, tc := range []struct {
		err       error
		want      string
		forbidden string
	}{
		{music.LyricsHTTPError{Status: 403}, "Spotify lyrics unavailable (HTTP 403)", ""},
		{errors.New("secret"), "lyrics unavailable on Spotify", "secret"},
	} {
		s.mu.Lock()
		s.load = func(_ context.Context, _ string) (music.Lyrics, error) { return music.Lyrics{}, tc.err }
		s.mu.Unlock()
		playback.Track.URI += "x"
		s.playing(playback)
		d.pulse()
		waitLyricsView(t, d, tc.want)
		text := d.view()
		if tc.forbidden != "" && strings.Contains(text, tc.forbidden) {
			t.Fatalf("error leak: %s", text)
		}
	}
}

func TestLyricsInstrumentalAndCachedAttribution(t *testing.T) {
	doc := music.Lyrics{Instrumental: true, Provider: "LRCLIB", Source: "lrclib", Cached: true, RefreshError: "private error"}
	s := parityLyricsService(doc)
	d := newLyricsSessionDriver(t, s, 80, 12)
	d.key("y")
	waitLyricsView(t, d, "instrumental")
	rows, _ := lyricParityRows(t, d, 80, 12)
	text := strings.Join(rows, " ")
	if !strings.Contains(text, "instrumental") || strings.Contains(text, "lyrics") || strings.Contains(text, "cached") || strings.Contains(text, "LRCLIB") || strings.Contains(text, "private error") {
		t.Fatalf("instrumental pane: %s", text)
	}
	s.mu.Lock()
	cached, source := s.document.Cached, s.document.Source
	s.mu.Unlock()
	if !cached || source != "lrclib" {
		t.Fatal("source metadata changed")
	}
}

func TestLyricsRetryAndPointerError(t *testing.T) {
	s := parityLyricsService(music.Lyrics{})
	s.load = func(_ context.Context, _ string) (music.Lyrics, error) {
		return music.Lyrics{}, errors.Join(errors.New("secret"), &music.LyricsHTTPError{Status: 403})
	}
	d := newLyricsSessionDriver(t, s, 120, 12)
	d.key("y")
	waitLyricsView(t, d, "Spotify lyrics unavailable (HTTP 403)")
	rows, _ := lyricParityRows(t, d, 120, 12)
	text := strings.Join(rows, " ")
	if !strings.Contains(text, "Spotify lyrics unavailable (HTTP 403)") || strings.Contains(text, "secret") {
		t.Fatalf("pointer error rendering: %s", text)
	}
}

func TestLyricsUnsyncedPaging(t *testing.T) {
	doc := music.Lyrics{Provider: "Spotify"}
	for i := range 30 {
		doc.Lines = append(doc.Lines, music.LyricLine{Text: fmt.Sprintf("verse %02d", i)})
	}
	s := parityLyricsService(doc)
	d := newLyricsSessionDriver(t, s, 80, 25)
	d.key("y")
	waitLyricsView(t, d, "verse 00")
	before, _ := lyricParityRows(t, d, 80, 25)
	visible := 0
	for _, row := range before {
		if strings.Contains(row, "verse ") {
			visible++
		}
	}
	if visible == 0 {
		t.Fatal("no lyrics viewport")
	}
	d.key("pgdown")
	rows, _ := lyricParityRows(t, d, 80, 25)
	text := strings.Join(rows, " ")
	want := fmt.Sprintf("verse %02d", max(1, visible-1))
	if firstVerse(d) != want || !strings.Contains(text, want) || strings.Contains(text, "lyrics (unsynced)") || strings.Contains(text, "Spotify") {
		t.Fatalf("paging: first %q want %q panel %s", firstVerse(d), want, text)
	}
	d.key("pgup")
	if firstVerse(d) != "verse 00" {
		t.Fatal("page up")
	}
	d.key("f")
	d.key("pgdown")
	if firstVerse(d) == "verse 00" {
		t.Fatal("F4 page down")
	}
	previous := firstVerse(d)
	d.key("s")
	d.key("pgdown")
	d.key("esc")
	if firstVerse(d) != previous {
		t.Fatal("input stole page key")
	}
	if got := s.requestsSnapshot(); len(got) != 1 {
		t.Fatalf("paging fetched lyrics: %v", got)
	}
}
