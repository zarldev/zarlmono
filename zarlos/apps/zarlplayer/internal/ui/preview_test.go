package ui_test

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

type previewParityService struct {
	driverService
	mu           sync.Mutex
	results      map[string]music.Result
	calls        map[string]int
	entered      chan string
	block        map[string]chan struct{}
	passwordless bool
}

func (s *previewParityService) PasswordlessSession() bool { return s.passwordless }
func (s *previewParityService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.TRACK || kind == music.ARTWORK {
		s.mu.Lock()
		s.calls[id]++
		result := s.results[id]
		blocked := s.block[id]
		s.mu.Unlock()
		if s.entered != nil {
			select {
			case s.entered <- id:
			default:
			}
		}
		if blocked != nil {
			select {
			case <-blocked:
			case <-ctx.Done():
				return music.Result{}, ctx.Err()
			}
		}
		return result, nil
	}
	return s.driverService.Get(ctx, kind, id, q)
}
func (s *previewParityService) count(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[id]
}
func previewParityDriver(t *testing.T, s *previewParityService) (*driver, *ui.Session, *bytes.Buffer, *ui.GraphicsOutput) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	buf := new(bytes.Buffer)
	output := session.AttachGraphics(buf)
	d := &driver{t: t, model: session}
	batch := session.Init()().(tea.BatchMsg)
	d.send(batch[0]())
	d.resize(80, 24)
	return d, session, buf, output
}
func previewParityWait(t *testing.T, d *driver, condition func() bool) {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		d.pulse()
		if condition() {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("preview condition not reached:\n%s", d.view())
}
func previewParityFlush(d *driver, b *bytes.Buffer, o *ui.GraphicsOutput) string {
	b.Reset()
	d.model.View()
	_, _ = o.WriteString("\x1b[2Jtext\n")
	return b.String()
}

func TestPreviewFailureRetriesOnlyAfterSelectionChange(t *testing.T) {
	for _, middleStarts := range []bool{false, true} {
		name := "rapid reselection"
		if middleStarts {
			name = "middle request already started"
		}
		t.Run(name, func(t *testing.T) {
			tracks := []music.Track{swapTrack(swapOld, "Missing", "missing"), swapTrack(swapNew, "Other", "other")}
			s := &previewParityService{driverService: driverService{library: []music.Playlist{{ID: "p", Name: "P", Tracks: tracks}}}, results: map[string]music.Result{}, calls: map[string]int{}, entered: make(chan string, 8), block: map[string]chan struct{}{}}
			d, _, _, _ := previewParityDriver(t, s)
			d.key("enter")
			previewParityWait(t, d, func() bool { return s.count(swapOld) == 1 })
			for range 100 {
				d.pulse()
			}
			if got := s.count(swapOld); got != 1 {
				t.Fatalf("failed artwork retried: %d", got)
			}
			d.key("down")
			d.pulse() // publish the middle cursor before the next selection
			if middleStarts {
				previewParityWait(t, d, func() bool { return s.count(swapNew) == 1 })
			}
			d.key("up")
			d.pulse()
			previewParityWait(t, d, func() bool { return s.count(swapOld) == 2 })
			if n := s.count(swapNew); n > 1 || middleStarts && n != 1 {
				t.Fatalf("middle calls=%d", n)
			}
			for range 100 {
				d.pulse()
			}
			if got := s.count(swapOld); got != 2 {
				t.Fatalf("reselection retried repeatedly: %d", got)
			}
		})
	}
}
func TestPreviewSelectionAndBounds(t *testing.T) {
	tracks := make([]music.Track, 40)
	for i := range tracks {
		tracks[i] = music.Track{URI: fmt.Sprintf("spotify:track:%024d", i), Title: "row", Artist: "artist", Album: "album"}
	}
	tracks[39].Title = "last selected"
	s := &previewParityService{driverService: driverService{library: []music.Playlist{{ID: "p", Name: "P", Tracks: tracks}}}}
	d, _, _, _ := previewParityDriver(t, s)
	d.key("enter")
	for range 39 {
		d.key("down")
	}
	lines := strings.Split(d.view(), "\n")
	if !strings.Contains(lines[14], "last selected") || lines[15] != strings.Repeat("─", 80) || !strings.Contains(lines[16], "last selected") || !strings.Contains(lines[17], "artist:") || !strings.Contains(lines[18], "album:") {
		t.Fatalf("preview/selection: %q", lines[14:22])
	}
	d.key("f")
	if strings.Contains(d.view(), "artist: artist") {
		t.Fatal("fullscreen preview")
	}
	d.key("esc")
	d.resize(80, 19)
	if strings.Contains(d.view(), "artist: artist") {
		t.Fatal("small screen preview")
	}
	d.resize(29, 24)
	if strings.Contains(d.view(), "artist: artist") {
		t.Fatal("narrow preview")
	}
}
func TestPreviewDividerOnlyWhenVisible(t *testing.T) {
	tracks := make([]music.Track, 40)
	for i := range tracks {
		tracks[i] = music.Track{URI: fmt.Sprintf("spotify:track:%024d", i), Title: "browser row", Artist: "Artist", Album: "Album"}
	}
	tracks[39].Title = "Selected Title"
	s := &previewParityService{driverService: driverService{library: []music.Playlist{{ID: "p", Name: "P", Tracks: tracks}}}}
	d, _, _, _ := previewParityDriver(t, s)
	d.key("enter")
	for range 39 {
		d.key("down")
	}
	lines := strings.Split(d.view(), "\n")
	if lines[15] != strings.Repeat("─", 80) || !strings.Contains(lines[14], "Selected Title") {
		t.Fatalf("divider: %q", lines[14:17])
	}
	for i, want := range []string{"Selected Title", "artist:", "album:", "label:", "", ""} {
		if !strings.Contains(lines[16+i], want) {
			t.Fatalf("preview row %d: %q", i, lines[16+i])
		}
	}
	if strings.TrimSpace(lines[22]) != "" || !strings.HasSuffix(lines[23], "0% ○") {
		t.Fatalf("footer: %q", lines[22:])
	}
	d.key("f")
	if strings.Split(d.view(), "\n")[15] == strings.Repeat("─", 80) {
		t.Fatal("fullscreen divider")
	}
	d.key("esc")
	for _, size := range []struct {
		w, h    int
		visible bool
	}{{80, 19, false}, {30, 20, false}, {30, 22, true}} {
		d.resize(size.w, size.h)
		view := d.view()
		if strings.Contains(view, "artist:") != size.visible {
			t.Fatalf("preview visibility at %dx%d:\n%s", size.w, size.h, view)
		}
	}
}
func TestPreviewLoadedMetadata(t *testing.T) {
	s := &previewParityService{driverService: driverService{library: []music.Playlist{{ID: "spotify:playlist:0000000000000000000001", Name: "Playlist", Description: "description", ImageURL: "playlist-cover", Tracks: []music.Track{{ImageURL: "first"}}}}, collections: music.Collections{Artists: []music.SavedItem{{ID: "a", Name: "Artist", ImageURL: "artist-image"}}, Albums: []music.SavedItem{{ID: "b", Name: "Album", Artist: "Artist", ImageURL: "album-image"}}, ArtistState: "ready", AlbumState: "ready"}}}
	d, _, _, _ := previewParityDriver(t, s)
	d.has("Playlist", "description")
	d.key("right")
	d.has("Artist")
	d.key("right")
	d.has("Album")
}
func TestPreviewUsesOnlyPreparedRows(t *testing.T) {
	rows := []string{"one", "two", "three", "four", "five"}
	raw := []byte("not a PNG")
	var c ui.ArtworkPreviewCache
	good := music.Artwork{ID: "cover", PNG: raw, Width: 10, Height: 10, FallbackRows: rows, PreparedVersion: 1}
	c.Store(good)
	found, ok := c.Find("cover")
	if !ok || !bytes.Equal(found.PNG, raw) || !equalRows(found.FallbackRows, rows) {
		t.Fatalf("prepared artwork: %+v", found)
	}
	raw[0] = 'X'
	rows[0] = "changed"
	again, _ := c.Find("cover")
	if string(again.PNG) != "not a PNG" || again.FallbackRows[0] != "one" {
		t.Fatal("cached native bytes/rows aliased caller")
	}
	for _, bad := range []music.Artwork{{ID: "old", PNG: good.PNG, FallbackRows: good.FallbackRows}, {ID: "future", PNG: good.PNG, FallbackRows: good.FallbackRows, PreparedVersion: 2}, {ID: "short", PNG: good.PNG, FallbackRows: good.FallbackRows[:4], PreparedVersion: 1}} {
		c.Store(bad)
		got, ok := c.Find(bad.ID)
		if !ok || len(got.PNG) == 0 {
			t.Fatalf("lost native bytes: %s", bad.ID)
		}
		if got.PreparedVersion == 1 && len(got.FallbackRows) == 5 {
			t.Fatalf("invalid prepared rows accepted: %s", bad.ID)
		}
	}
	c.Prepare("cover", 16)
	frame, placement := c.Commands("cover", 16)
	if !strings.Contains(frame, "a=T") || !strings.Contains(placement, "c=10,r=5") {
		t.Fatalf("commands: %q %q", frame, placement)
	}
	if f, p := c.Commands("cover", 17); f != "" || p != "" {
		t.Fatal("stale geometry")
	}
	c.Clear()
	if _, ok := c.Find("cover"); ok || c.Usage().Entries != 0 {
		t.Fatal("clear retained artwork")
	}
}
func equalRows(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
func TestPreviewLoaderCancellationAndClose(t *testing.T) {
	old := swapTrack(swapOld, "Old", "old")
	next := swapTrack(swapNew, "New", "new")
	s := &previewParityService{driverService: driverService{library: []music.Playlist{{ID: "p", Name: "P", Tracks: []music.Track{old, next}}}}, results: map[string]music.Result{swapNew: swapReady(next, swapPNG(21), "BBBBBBBBBB")}, calls: map[string]int{}, entered: make(chan string, 4), block: map[string]chan struct{}{swapOld: make(chan struct{})}}
	d, session, _, _ := previewParityDriver(t, s)
	d.key("enter")
	previewParityWait(t, d, func() bool { return s.count(swapOld) == 1 })
	d.key("down")
	previewParityWait(t, d, func() bool { return s.count(swapNew) == 1 })
	session.Close()
	if s.count(swapOld) != 1 || s.count(swapNew) != 1 {
		t.Fatal("worker did not cancel old and deliver latest")
	}
}
func TestPreviewImmediateGetAndGeneration(t *testing.T) {
	tracks := []music.Track{swapTrack(swapOld, "one", "same"), swapTrack(swapNew, "two", "same"), swapTrack(swapThird, "three", "other")}
	s := &previewParityService{driverService: driverService{library: []music.Playlist{{ID: "p", Name: "P", Tracks: tracks}}}, results: map[string]music.Result{swapOld: swapReady(tracks[0], swapPNG(31), "AAAAAAAAAA"), swapNew: swapReady(tracks[1], swapPNG(31), "AAAAAAAAAA"), swapThird: swapReady(tracks[2], swapPNG(91), "CCCCCCCCCC")}, calls: map[string]int{}}
	d, _, _, _ := previewParityDriver(t, s)
	d.key("enter")
	previewParityWait(t, d, func() bool { return s.count(swapOld) == 1 })
	d.key("down")
	d.has("two")
	for range 20 {
		d.pulse()
	}
	if s.count(swapNew) != 1 {
		t.Fatal("same-cover entity Get retried")
	}
	d.key("down")
	previewParityWait(t, d, func() bool { return s.count(swapThird) == 1 })
	d.has("three")
}
func TestPreviewPlaylistUnknownAndKnownEmpty(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(strconv.FormatBool(cached), func(t *testing.T) {
			s := &previewParityService{driverService: driverService{library: []music.Playlist{{ID: "p", Name: "Playlist", Cached: cached}}}}
			d, _, _, _ := previewParityDriver(t, s)
			text := d.view()
			if cached {
				if !strings.Contains(text, "0 tracks") {
					t.Fatal("cached empty missing")
				}
			} else if strings.Contains(text, "0 tracks") || !strings.Contains(text, "not cached") {
				t.Fatalf("unknown count: %s", text)
			}
		})
	}
}
func TestDemoPreviewReusesHeaderWithoutViewMutation(t *testing.T) {
	s := &previewParityService{driverService: driverService{library: []music.Playlist{{ID: "p", Name: "P", Tracks: []music.Track{swapTrack(swapOld, "Demo", "demo://cover")}}}, playback: music.Playback{Ready: true, Track: swapTrack(swapOld, "Demo", "demo://cover")}}}
	d, _, b, o := previewParityDriver(t, s)
	d.key("enter")
	before := d.model.View().Content
	d.model.View()
	after := d.model.View().Content
	if strings.Count(before, "\x1b_Ga=T") != strings.Count(after, "\x1b_Ga=T") {
		t.Fatal("View uploaded artwork")
	}
	for _, content := range []string{before, after} {
		lines := strings.Split(content, "\n")
		for row := 16; row < 21 && row < len(lines); row++ {
			if strings.Contains(lines[row][:min(10, len(lines[row]))], "▀") {
				t.Fatal("native preview rectangle contains half blocks")
			}
		}
	}
	_ = previewParityFlush(d, b, o)
}
func TestPasswordlessHomeDisconnectedHints(t *testing.T) {
	s := &previewParityService{passwordless: true}
	d, _, _, _ := previewParityDriver(t, s)
	for _, col := range []int{0, 1, 2} {
		if col > 0 {
			d.key("right")
		}
		if !strings.Contains(d.view(), "connect via m menu") {
			t.Fatalf("column %d disconnected hint", col)
		}
	}
}
