package ui_test

import (
	"bytes"
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func lyricsControlDriver(t *testing.T, s *lyricsPlaybackService) (*driver, *bytes.Buffer) {
	t.Helper()
	d := newLyricsSessionDriver(t, s, 100, 30)
	out := new(bytes.Buffer)
	d.model.(*ui.Session).AttachGraphics(out)
	return d, out
}

func lyricsControlView(d *driver, out *bytes.Buffer) string {
	out.Reset()
	return d.view()
}

func lyricsControlWait(t *testing.T, d *driver, out *bytes.Buffer, want string) {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		d.pulse()
		if strings.Contains(lyricsControlView(d, out), want) {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("lyrics view missing %q: %q", want, lyricsControlView(d, out))
}

func TestLyricsExplicitToggleAndSharedView(t *testing.T) {
	s := &lyricsPlaybackService{playback: music.Playback{Ready: true, Track: music.Track{URI: "spotify:track:a"}}, document: music.Lyrics{Synced: true, Provider: "Spotify", Lines: []music.LyricLine{{Text: "first"}, {StartMS: 1000, Text: "東京 🌙"}}}}
	d, out := lyricsControlDriver(t, s)
	d.pulse()
	if got := s.requestsSnapshot(); len(got) != 0 {
		t.Fatalf("implicit request: %v", got)
	}
	d.key("y")
	lyricsControlWait(t, d, out, "first")
	if got := s.requestsSnapshot(); len(got) != 1 || got[0] != "spotify:track:a" {
		t.Fatalf("request: %v", got)
	}
	d.key("f")
	if v := lyricsControlView(d, out); !strings.Contains(v, "first") {
		t.Fatalf("mode not shared with artwork: %q", v)
	}
	d.key("y")
	if v := lyricsControlView(d, out); !strings.Contains(v, "first") {
		t.Fatalf("art did not switch to both: %q", v)
	}
	d.key("y")
	if v := lyricsControlView(d, out); strings.Contains(v, "first") {
		t.Fatalf("art did not cycle off: %q", v)
	}
	d.key("y")
	if got := s.requestsSnapshot(); len(got) != 1 {
		t.Fatalf("None requested lyrics: %v", got)
	}
	d.key("y") // spectrum → lyrics, using the cached document
	d.pulse()
	if got := s.requestsSnapshot(); len(got) != 1 {
		t.Fatalf("mode flip refetched cached document: %v", got)
	}
	d.key("q")
	d.key("s")
	d.key("y")
	if v := lyricsControlView(d, out); !strings.Contains(v, "> y") || !strings.Contains(v, "first") {
		t.Fatalf("search focus lost: %q", v)
	}
	d.key("esc")
	d.key("m")
	for range 4 {
		d.key("down")
	}
	d.key("enter")
	d.key("y")
	if v := lyricsControlView(d, out); !strings.Contains(v, "> y") || !strings.Contains(v, "first") {
		t.Fatalf("open focus lost: %q", v)
	}
	d.key("esc")
	d.key("esc")
	d.key("m")
	d.key("home")
	d.key("enter")
	d.key("y")
	if v := lyricsControlView(d, out); !strings.Contains(v, "> •") || !strings.Contains(v, "first") {
		t.Fatalf("pass focus lost: %q", v)
	}
	d.key("esc")
	d.key("esc")
	d.key("h")
	d.key("y")
	if v := lyricsControlView(d, out); !strings.Contains(v, "first") || !strings.Contains(v, "help") {
		t.Fatalf("modal toggle: %q", v)
	}
}

func TestLyricsSwitchCancelsAndStaleResults(t *testing.T) {
	entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	s := &lyricsPlaybackService{playback: music.Playback{Ready: true, Account: "old", Track: music.Track{URI: "spotify:track:a"}}}
	s.load = func(ctx context.Context, uri string) (music.Lyrics, error) {
		if uri == "spotify:track:a" {
			close(entered)
			<-ctx.Done()
			close(canceled)
			<-release
			return music.Lyrics{TrackURI: uri, Lines: []music.LyricLine{{Text: "stale old account"}}}, nil
		}
		return music.Lyrics{TrackURI: uri, Lines: []music.LyricLine{{Text: "second"}}}, nil
	}
	d, out := lyricsControlDriver(t, s)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	d.key("y")
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("first request")
	}
	s.playing(music.Playback{Ready: true, Account: "new", Track: music.Track{URI: "spotify:track:b"}})
	d.pulse()
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("superseded request not canceled")
	}
	close(release)
	lyricsControlWait(t, d, out, "second")
	if v := lyricsControlView(d, out); strings.Contains(v, "stale old account") {
		t.Fatalf("stale result: %q", v)
	}
	if got := s.requestsSnapshot(); len(got) != 2 || got[0] != "spotify:track:a" || got[1] != "spotify:track:b" {
		t.Fatalf("requests: %v", got)
	}
	// A late result for the previous account cannot replace the current document.
	d.pulse()
	if v := lyricsControlView(d, out); !strings.Contains(v, "second") || strings.Contains(v, "stale old account") {
		t.Fatalf("stale account accepted: %q", v)
	}
	// Keep the URI identical while changing only the account; the first Get
	// deliberately returns a late success despite cancellation.
	oldStarted, oldCanceled, oldRelease := make(chan struct{}), make(chan struct{}), make(chan struct{})
	other := &lyricsPlaybackService{playback: music.Playback{Ready: true, Account: "old", Track: music.Track{URI: "spotify:track:b"}}}
	other.load = func(ctx context.Context, uri string) (music.Lyrics, error) {
		select {
		case <-oldStarted:
			return music.Lyrics{TrackURI: uri, Lines: []music.LyricLine{{Text: "new account lyric"}}}, nil
		default:
			close(oldStarted)
			<-ctx.Done()
			close(oldCanceled)
			<-oldRelease
			return music.Lyrics{TrackURI: uri, Lines: []music.LyricLine{{Text: "old account lyric"}}}, nil
		}
	}
	second, secondOut := lyricsControlDriver(t, other)
	t.Cleanup(func() {
		select {
		case <-oldRelease:
		default:
			close(oldRelease)
		}
	})
	second.key("y")
	select {
	case <-oldStarted:
	case <-time.After(time.Second):
		t.Fatal("old account request missing")
	}
	other.playing(music.Playback{Ready: true, Account: "new", Track: music.Track{URI: "spotify:track:b"}})
	second.pulse()
	select {
	case <-oldCanceled:
	case <-time.After(time.Second):
		t.Fatal("old account request not canceled")
	}
	close(oldRelease)
	lyricsControlWait(t, second, secondOut, "new account lyric")
	second.pulse()
	if v := lyricsControlView(second, secondOut); strings.Contains(v, "old account lyric") || !strings.Contains(v, "new account lyric") {
		t.Fatalf("stale account accepted: %q", v)
	}
}

func TestLyricsIdentityAndConnectionMessages(t *testing.T) {
	s := &lyricsPlaybackService{playback: music.Playback{Ready: true, Account: "account-a", Track: music.Track{URI: "spotify:track:a"}}, document: music.Lyrics{Lines: []music.LyricLine{{Text: "old secret lyric"}}}}
	d, out := lyricsControlDriver(t, s)
	d.key("y")
	lyricsControlWait(t, d, out, "old secret lyric")
	d.key("f")
	for _, playback := range []music.Playback{
		{Ready: true, Account: "account-a", Track: music.Track{URI: "spotify:track:b"}},
		{Ready: true, Account: "account-b", Track: music.Track{URI: "spotify:track:a"}},
		{Ready: true, Track: music.Track{URI: "spotify:episode:abc"}},
		{Ready: false},
	} {
		s.playing(playback)
		d.pulse()
		if v := lyricsControlView(d, out); strings.Contains(v, "old secret lyric") {
			t.Fatalf("stale lyric shown for %+v: %q", playback, v)
		}
	}
	if v := lyricsControlView(d, out); !strings.Contains(v, "connect to Spotify for lyrics") {
		t.Fatalf("disconnected message: %q", v)
	}
	s.playing(music.Playback{Ready: true})
	d.pulse()
	if v := lyricsControlView(d, out); !strings.Contains(v, "nothing playing") || strings.Contains(v, "old secret lyric") {
		t.Fatalf("idle message or retained document: %q", v)
	}
	s.playing(music.Playback{Ready: true, Track: music.Track{URI: "spotify:episode:abc"}})
	d.pulse()
	if v := lyricsControlView(d, out); !strings.Contains(v, "unsupported for episodes") {
		t.Fatalf("episode message: %q", v)
	}
}

func TestLyricsLoaderShutdown(t *testing.T) {
	started, exited := make(chan struct{}), make(chan struct{})
	s := &lyricsPlaybackService{playback: music.Playback{Ready: true, Track: music.Track{URI: "spotify:track:a"}}}
	s.load = func(ctx context.Context, _ string) (music.Lyrics, error) {
		close(started)
		<-ctx.Done()
		close(exited)
		return music.Lyrics{}, ctx.Err()
	}
	d, _ := lyricsControlDriver(t, s)
	d.key("y")
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("worker did not start")
	}
	done := make(chan struct{})
	go func() { d.model.(*ui.Session).Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not join")
	}
	select {
	case <-exited:
	default:
		t.Fatal("worker not canceled")
	}
}
