package service_test

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/providers/lrclib"
)

type lyricsFixtureTransport func(*http.Request) (*http.Response, error)

func (f lyricsFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// This connects the real LRCLIB parser, fallback policy, native negative cache
// and durable source cache. The transport is synthetic: no network is possible.
func TestSpotifyDenialToLRCLIBLyricsAndLocalRestart(t *testing.T) {
	testContext := t.Context()
	ctx := testContext
	dir := t.TempDir()
	path := filepath.Join(dir, "library.db")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var requests atomic.Int32
	client := &lrclib.LRCLIB{HTTPClient: &http.Client{Transport: lyricsFixtureTransport(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		q := r.URL.Query()
		if r.URL.Scheme != "https" || r.URL.Host != "lrclib.net" || r.URL.Path != "/api/get" || q.Get("track_name") != "Track CASE" || q.Get("artist_name") != "Artist CASE" || q.Get("album_name") != "Album CASE" || q.Get("duration") != "123" || len(q) != 4 || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || strings.Contains(r.URL.String(), "spotify") {
			t.Error("external request included wrong identity/metadata or a credential")
		}
		body := `{"trackName":"Track CASE","artistName":"Artist CASE","albumName":"Album CASE","duration":123,"syncedLyrics":"[00:01.00]First CASE\n[00:02.00]\n[00:03.00]Second CASE"}`
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}}
	newEngine := func() *lyricsFixtureEngine {
		return &lyricsFixtureEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a", Track: music.Track{URI: offsetLyricsURI, Title: "Track CASE", Artist: "Artist CASE", Album: "Album CASE", DurationMS: 123000}}}, failure: &music.LyricsHTTPError{Status: 403}}
	}
	e := newEngine()
	s := service.New(ctx, store, e, dir, "a")
	defer s.Close()
	s.EnableLyricsFallback(client)
	if requests.Load() != 0 {
		t.Fatal("configuration issued external request")
	}
	doc, err := s.Lyrics(ctx, offsetLyricsURI)
	if err != nil || !doc.Synced || doc.Provider != "LRCLIB" || doc.Source != "lrclib" || len(doc.Lines) != 3 || doc.Lines[0].Text != "First CASE" || doc.Lines[0].EndMS != 2000 || doc.Lines[1].Text != "" || requests.Load() != 1 {
		t.Fatalf("fallback parsing: %+v %v external=%d", doc, err, requests.Load())
	}
	if _, found, err := store.LyricsFallbackSetting(ctx, "a"); err != nil || found {
		t.Fatal("lyrics playback unexpectedly required or wrote an approval setting")
	}
	doc.Lines[0].Text = "caller mutation"
	if err := s.Close(); err != nil {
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
	e2 := newEngine()
	s2 := service.New(ctx, store, e2, dir, "a")
	defer s2.Close()
	s2.EnableLyricsFallback(client)
	cached, err := s2.Lyrics(ctx, offsetLyricsURI)
	if err != nil || !cached.Cached || cached.Lines[0].Text != "First CASE" || requests.Load() != 1 || e2.reads != 0 {
		t.Fatalf("restart refetched or mixed providers: %+v %v external=%d native=%d", cached, err, requests.Load(), e2.reads)
	}
	if err := s2.SetLyricsFallbackConsent(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Lyrics(ctx, offsetLyricsURI); err == nil || requests.Load() != 1 {
		t.Fatal("revocation was bypassed by the source cache")
	}
}
