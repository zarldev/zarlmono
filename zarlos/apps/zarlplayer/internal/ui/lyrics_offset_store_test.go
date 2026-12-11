package ui_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestPersistedLyricsOffsetSourceAndPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &lyricsPlaybackService{playback: music.Playback{Ready: true, Playing: true, Account: "account-a", Track: music.Track{URI: "spotify:track:a"}, PositionMS: 1150}, source: "lrclib", document: music.Lyrics{Synced: true, OffsetSet: true, OffsetMS: 200, Lines: []music.LyricLine{{StartMS: 0, Text: "first"}, {StartMS: 1000, Text: "second"}}}}
		d := newLyricsSessionDriver(t, s, 90, 30)
		d.key("y")
		waitLyricsView(t, d, "second")
		if !strings.Contains(offsetMenu(d), "current +200ms") {
			t.Fatalf("saved offset not applied: %s", d.view())
		}
		offsetAction(d, 7)
		offsetAction(d, 7)
		if !strings.Contains(offsetMenu(d), "current +400ms") {
			t.Fatal("key adjustment not immediate")
		}
		// Switch away and back: the provider's older offset must not undo local timing.
		s.playing(music.Playback{Ready: true, Account: "account-a", Track: music.Track{URI: "spotify:track:b"}})
		d.pulse()
		s.playing(music.Playback{Ready: true, Account: "account-a", Track: music.Track{URI: "spotify:track:a"}, PositionMS: 1150})
		d.pulse()
		waitLyricsView(t, d, "second")
		if !strings.Contains(offsetMenu(d), "current +400ms") {
			t.Fatalf("stale result reset optimistic offset: %s", d.view())
		}
		// Closing the real session flushes the last value without waiting for wall time.
		d.model.(*ui.Session).Close()
		writes := s.writesSnapshot()
		if len(writes) != 1 || writes[0] != (lyricsTimingWrite{"account-a", "spotify:track:a", "lrclib", 400}) {
			t.Fatalf("coalesced write: %+v", writes)
		}
	})
}

func TestLyricsOffsetWriteFailureAndUnknownSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &lyricsPlaybackService{playback: music.Playback{Ready: true, Account: "account-a", Track: music.Track{URI: "spotify:track:a"}}, document: music.Lyrics{Synced: true, Lines: []music.LyricLine{{StartMS: 0, Text: "first"}, {StartMS: 1000, Text: "second"}}}, writeErr: errors.New("private database location")}
		d := newLyricsSessionDriver(t, s, 90, 30)
		d.key("y")
		waitLyricsView(t, d, "second")
		offsetAction(d, 7)
		if len(s.writesSnapshot()) != 0 || !strings.Contains(offsetMenu(d), "current +100ms") {
			t.Fatal("unknown source sent a command or implied persistence")
		}
		d.model.(*ui.Session).Close()
		s2 := &lyricsPlaybackService{playback: music.Playback{Ready: true, Account: "account-a", Track: music.Track{URI: "spotify:track:a"}}, source: "lrclib", document: music.Lyrics{Synced: true, Lines: []music.LyricLine{{StartMS: 0, Text: "first"}, {StartMS: 1000, Text: "second"}}}, writeErr: errors.New("private database location")}
		d2 := newLyricsSessionDriver(t, s2, 90, 30)
		d2.key("y")
		waitLyricsView(t, d2, "second")
		offsetAction(d2, 7)
		if !strings.Contains(offsetMenu(d2), "current +100ms") {
			t.Fatalf("timing action did not apply: %s", offsetMenu(d2))
		}
		d2.model.(*ui.Session).Close()
		d2.pulse()
		if !strings.Contains(d2.view(), "could not save lyrics timing") {
			t.Fatalf("failure status missing, writes=%+v: %s", s2.writesSnapshot(), d2.view())
		}
		if !strings.Contains(offsetMenu(d2), "current +100ms") {
			t.Fatal("failed write rolled back optimistic offset")
		}
	})
}

func TestLyricsOffsetSourceAccountAndGenerationIsolation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &lyricsPlaybackService{playback: music.Playback{Ready: true, Account: "account-a", Track: music.Track{URI: "spotify:track:a"}, PositionMS: 1150}, source: "lrclib", document: music.Lyrics{Synced: true, OffsetSet: true, OffsetMS: 200, Lines: []music.LyricLine{{StartMS: 0, Text: "first"}, {StartMS: 1000, Text: "second"}}}}
		d := newLyricsSessionDriver(t, s, 90, 30)
		d.key("y")
		waitLyricsView(t, d, "second")
		offsetAction(d, 7)
		if !strings.Contains(offsetMenu(d), "current +300ms") {
			t.Fatal("local source offset not applied")
		}
		// A different account with the same track and source must load its own timing.
		p := s.Snapshot()
		p.Account = "account-b"
		s.playing(p)
		d.pulse()
		waitLyricsView(t, d, "second")
		if !strings.Contains(offsetMenu(d), "current +200ms") {
			t.Fatalf("account inherited local adjustment: %s", offsetMenu(d))
		}
		// A different source under the original account must not inherit LRCLIB timing.
		s.mu.Lock()
		s.source = "spotify"
		s.document.Source = "spotify"
		s.document.OffsetSet = false
		s.document.OffsetMS = 0
		s.mu.Unlock()
		p.Account = "account-a"
		s.playing(p)
		d.pulse()
		waitLyricsView(t, d, "second")
		if !strings.Contains(offsetMenu(d), "current +0ms") {
			t.Fatalf("source inherited LRCLIB timing: %s", offsetMenu(d))
		}
		s.mu.Lock()
		s.source = "lrclib"
		s.document.Source = "lrclib"
		s.document.OffsetSet = true
		s.document.OffsetMS = 200
		s.mu.Unlock()
		p.Track.URI = "spotify:track:b"
		s.playing(p)
		d.pulse()
		p.Track.URI = "spotify:track:a"
		s.playing(p)
		d.pulse()
		waitLyricsView(t, d, "second")
		if !strings.Contains(offsetMenu(d), "current +200ms") {
			t.Fatalf("returning source did not apply its saved timing after write completion: %s", offsetMenu(d))
		}
		d.model.(*ui.Session).Close()
		writes := s.writesSnapshot()
		if len(writes) != 1 || writes[0] != (lyricsTimingWrite{"account-a", "spotify:track:a", "lrclib", 300}) {
			t.Fatalf("account/source write mismatch: %+v", writes)
		}
	})
}

func TestLyricsOffsetStaleGenerationCannotReplaceCurrentTrack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started, release := make(chan struct{}, 1), make(chan struct{})
		s := &lyricsPlaybackService{playback: music.Playback{Ready: true, Account: "one", Track: music.Track{URI: "spotify:track:a"}, PositionMS: 1150}, source: "lrclib", document: music.Lyrics{Synced: true, Lines: []music.LyricLine{{StartMS: 0, Text: "first"}, {StartMS: 1000, Text: "second"}}}}
		s.load = func(_ context.Context, uri string) (music.Lyrics, error) {
			if uri == "spotify:track:a" {
				started <- struct{}{}
				<-release
				return music.Lyrics{Synced: true, OffsetSet: true, OffsetMS: 900, Lines: []music.LyricLine{{Text: "obsolete generation"}}}, nil
			}
			return music.Lyrics{Synced: true, OffsetSet: true, OffsetMS: 200, Lines: []music.LyricLine{{StartMS: 0, Text: "first"}, {StartMS: 1000, Text: "second"}}}, nil
		}
		d := newLyricsSessionDriver(t, s, 90, 30)
		d.key("y")
		d.pulse()
		synctest.Wait()
		select {
		case <-started:
		default:
			t.Fatal("first generation did not start")
		}
		p := s.Snapshot()
		p.Track.URI = "spotify:track:b"
		s.playing(p)
		d.pulse()
		close(release)
		waitLyricsView(t, d, "second")
		if strings.Contains(d.view(), "obsolete generation") || !strings.Contains(offsetMenu(d), "current +200ms") {
			t.Fatalf("obsolete generation changed current timing: %s", d.view())
		}
		offsetAction(d, 7)
		d.model.(*ui.Session).Close()
		if got := s.writesSnapshot(); len(got) != 1 || got[0] != (lyricsTimingWrite{"one", "spotify:track:b", "lrclib", 300}) {
			t.Fatalf("stale generation write identity: %+v", got)
		}
	})
}

func TestLyricsOffsetBlockedWriteCoalescesLatestAndFlushes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &blockedOffsetService{
			lyricsPlaybackService: lyricsPlaybackService{playback: music.Playback{Ready: true, Account: "one", Track: music.Track{URI: "spotify:track:a"}}, source: "lrclib", document: music.Lyrics{Synced: true, Lines: []music.LyricLine{{StartMS: 0, Text: "first"}, {StartMS: 1000, Text: "second"}}}},
			entered:               make(chan lyricsTimingWrite, 3), release: make(chan struct{}), contexts: make(chan error, 3),
		}
		d := blockedOffsetDriver(t, s)
		released := false
		t.Cleanup(func() {
			if !released {
				close(s.release)
			}
		})
		d.key("y")
		waitLyricsView(t, d, "second")
		offsetAction(d, 7)
		// Let the writer's debounce elapse, then hold its first real setter call.
		d.pulse()
		time.Sleep(200 * time.Millisecond) // Virtual synctest time elapses past debounce.
		synctest.Wait()
		select {
		case got := <-s.entered:
			if got != (lyricsTimingWrite{"one", "spotify:track:a", "lrclib", 100}) {
				t.Fatalf("first write: %+v", got)
			}
		default:
			t.Fatal("setter was not entered")
		}
		offsetAction(d, 7)
		offsetAction(d, 7)
		if !strings.Contains(offsetMenu(d), "current +300ms") {
			t.Fatal("blocked writer delayed visible timing")
		}
		close(s.release)
		released = true
		d.model.(*ui.Session).Close()
		select {
		case got := <-s.entered:
			if got != (lyricsTimingWrite{"one", "spotify:track:a", "lrclib", 300}) {
				t.Fatalf("latest write: %+v", got)
			}
		default:
			t.Fatal("close did not flush latest value")
		}
		select {
		case extra := <-s.entered:
			t.Fatalf("intermediate value was persisted: %+v", extra)
		default:
		}
		<-s.contexts // The in-flight write may be canceled by shutdown.
		if err := <-s.contexts; err != nil {
			t.Fatalf("close flush received canceled context: %v", err)
		}
	})
}
