package ui_test

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	musicservice "github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/providers/demo"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/providers/lrclib"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

type playingLyricsEngine struct {
	*demo.Demo
	state  music.Playback
	native atomic.Int32
}

func (e *playingLyricsEngine) Snapshot() music.Playback { return e.state }
func (e *playingLyricsEngine) Lyrics(context.Context, string) (music.Lyrics, error) {
	e.native.Add(1)
	return music.Lyrics{}, music.LyricsHTTPError{Status: 403}
}

type lyricsUITransport func(*http.Request) (*http.Response, error)

func (f lyricsUITransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPlayingTrackStored403ToFallbackReachesActualPane(t *testing.T) {
	for _, partial := range []bool{false, true} {
		name := "complete snapshot"
		if partial {
			name = "partial snapshot with complete local metadata"
		}
		t.Run(name, func(t *testing.T) { testPlayingTrackStored403ToPane(t, partial) })
	}
}

func testPlayingTrackStored403ToPane(t *testing.T, partial bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dir := t.TempDir()
	path := filepath.Join(dir, "library.db")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uri = "spotify:track:0123456789012345678901"
	track := music.Track{URI: uri, Title: "Track CASE", Artist: "Artist CASE", Album: "Album CASE", DurationMS: 123000}
	checked := time.Now().Add(-time.Minute)
	if err := store.PutTrackMetadata(ctx, "fixture", []music.Track{track}, checked); err != nil {
		t.Fatal(err)
	}
	retryAt := time.Now().Add(5 * time.Minute)
	if err := store.PutLyrics(ctx, "fixture", uri, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: retryAt}); err != nil {
		t.Fatal(err)
	}
	current := track
	if partial {
		current = music.Track{URI: uri, Title: track.Title}
	}
	engine := &playingLyricsEngine{Demo: demo.NewDemo(), state: music.Playback{Ready: true, Playing: true, Account: "fixture", PositionMS: 1500, Track: current}}
	var requests atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	client := &lrclib.LRCLIB{HTTPClient: &http.Client{Transport: lyricsUITransport(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		q := r.URL.Query()
		if r.URL.Host != "lrclib.net" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || strings.Contains(r.URL.RawQuery, "spotify") || q.Get("track_name") != track.Title || q.Get("artist_name") != track.Artist || q.Get("album_name") != track.Album || q.Get("duration") != "123" {
			t.Error("unexpected credential/identity egress")
		}
		close(entered)
		select {
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		body := `{"trackName":"Track CASE","artistName":"Artist CASE","albumName":"Album CASE","duration":123,"syncedLyrics":"[00:01.00]First CASE line\n[00:03.00]Second CASE line"}`
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}}
	service := musicservice.New(ctx, store, engine, dir, "fixture")
	defer service.Close()
	service.EnableLyricsFallback(client)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(ctx, service, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	d := &driver{t: t, model: session}
	batch, ok := session.Init()().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing library startup")
	}
	d.send(batch[0]())
	d.resize(100, 30)
	d.pulse()
	d.key("y")
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("actual Get(TRACK) UI path failed to request the configured fallback")
	}
	if engine.native.Load() != 0 || requests.Load() != 1 {
		t.Fatalf("cached Spotify denial caused redundant request: native=%d fallback=%d", engine.native.Load(), requests.Load())
	}
	close(release)
	waitLyricsView(t, d, "First CASE line")
	if engine.native.Load() != 0 || requests.Load() != 1 {
		t.Fatalf("redundant request: native=%d fallback=%d", engine.native.Load(), requests.Load())
	}
	for _, overlay := range []string{"", "art"} {
		if overlay == "art" {
			d.key("f")
		}
		text := d.view()
		if !strings.Contains(text, "First CASE line") || strings.Contains(text, "HTTP 403") || strings.Contains(text, "LRCLIB") {
			t.Fatalf("lyrics did not reach %q pane cleanly: %q", overlay, text)
		}
	}
	nativeRecord, found, err := store.GetLyrics(ctx, "fixture", uri)
	if err != nil || !found || nativeRecord.Status != 403 || nativeRecord.RetryAt.UnixMilli() != retryAt.UnixMilli() {
		t.Fatalf("fallback changed native cooldown: found=%t record=%+v wanted=%s error=%v", found, nativeRecord, retryAt, err)
	}
	session.Close()
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	engine2 := &playingLyricsEngine{Demo: demo.NewDemo(), state: engine.state}
	service2 := musicservice.New(ctx, store, engine2, dir, "fixture")
	defer service2.Close()
	service2.EnableLyricsFallback(client)
	result, err := service2.Get(ctx, music.TRACK, uri, music.Query{Parts: music.Metadata | music.LyricsPart})
	if err != nil {
		t.Fatal(err)
	}
	details := result.Value.(music.TrackDetails)
	if details.Lyrics.State != music.Ready || details.Lyrics.Document.Lines[0].Text != "First CASE line" || engine2.native.Load() != 0 || requests.Load() != 1 {
		t.Fatalf("reopened actual track path missed local fallback: %+v native=%d fallback=%d", details.Lyrics, engine2.native.Load(), requests.Load())
	}
}
