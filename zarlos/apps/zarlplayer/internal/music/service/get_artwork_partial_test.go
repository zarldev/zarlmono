package service_test

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func testArtworkPNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestGetArtworkPersistenceFailureReturnsUsableImage(t *testing.T) {
	testContext := t.Context()
	s := newServiceFixture(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "artwork"), []byte("block directory"), 0600); err != nil {
		t.Fatal(err)
	}
	data := testArtworkPNG(t)
	var mu sync.Mutex
	calls := 0
	rt := artworkTransport(func(*http.Request) (*http.Response, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return &http.Response{StatusCode: http.StatusOK, Body: ioCloser{bytes.NewReader(data)}, Header: make(http.Header)}, nil
	})
	configureArtworkMigration(t, s.Service, dir, rt)
	id := "https://i.scdn.co/image/persist-failure"
	for n := range 2 {
		r, err := s.Get(testContext, music.ARTWORK, id, music.Query{})
		if err != nil {
			t.Fatal(err)
		}
		art, ok := r.Value.(music.Artwork)
		if !ok || len(art.PNG) == 0 || art.Width != 2 || art.Height != 3 || r.State.State != music.Ready || r.State.VerifiedAt.IsZero() {
			t.Fatalf("unusable art: %+v", r)
		}
		if r.State.RefreshProblem == nil || r.State.RefreshProblem.Category != "local-storage" || r.State.RefreshProblem.Provenance != "artwork" || strings.Contains(r.State.RefreshProblem.Status, dir) {
			t.Fatalf("unsafe problem: %+v", r.State.RefreshProblem)
		}
		if n == 0 && r.State.Layer != music.Provider || n == 1 && r.State.Layer != music.Memory {
			t.Fatalf("layer %d: %s", n, r.State.Layer)
		}
	}
	mu.Lock()
	got := calls
	mu.Unlock()
	if got != 1 {
		t.Fatalf("HTTP calls: %d", got)
	}
}

func TestGetPlaylistPrefetchesCompleteTracksOnly(t *testing.T) {
	testContext := t.Context()
	s := newServiceFixture(t)
	data := testArtworkPNG(t)
	var mu sync.Mutex
	calls := make(map[string]int)
	rt := artworkTransport(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		calls[req.URL.String()]++
		mu.Unlock()
		return &http.Response{StatusCode: http.StatusOK, Body: ioCloser{bytes.NewReader(data)}, Header: make(http.Header)}, nil
	})
	configureArtworkMigration(t, s.Service, t.TempDir(), rt)
	id := "spotify:playlist:0123456789ABCDEFGHIJKL"
	urls := []string{"https://i.scdn.co/image/prefetch-one", "https://i.scdn.co/image/prefetch-two"}
	p := music.Playlist{ID: id, Name: "Playlist", FetchedAt: time.Now(), NextCheck: time.Now().Add(time.Hour), Tracks: []music.Track{
		{URI: "spotify:track:0123456789ABCDEFGHIJKL", ImageURL: urls[0]},
		{URI: "spotify:track:0123456789ABCDEFGHIJKM", ImageURL: urls[1]},
		{URI: "spotify:track:0123456789ABCDEFGHIJKN", ImageURL: urls[0]},
		{URI: "spotify:track:0123456789ABCDEFGHIJKP", ImageURL: "https://untrusted.example/image"},
	}}
	if err := s.store.Put(testContext, "a", p); err != nil {
		t.Fatal(err)
	}
	for _, q := range []music.Query{{Policy: music.LocalOnly, Parts: music.Tracks}, {Parts: music.Metadata}} {
		if _, err := s.Get(testContext, music.PLAYLIST, id, q); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	before := len(calls)
	mu.Unlock()
	if before != 0 {
		t.Fatalf("unexpected metadata/local-only HTTP: %d", before)
	}
	r, err := s.Get(testContext, music.PLAYLIST, id, music.Query{Parts: music.Metadata | music.Tracks})
	if err != nil || r.State.State != music.Ready || len(r.Value.(music.PlaylistDetails).Playlist.Tracks) != 4 {
		t.Fatalf("playlist: %+v %v", r, err)
	}
	deadline := time.After(3 * time.Second)
	for {
		mu.Lock()
		a, b, count := calls[urls[0]], calls[urls[1]], len(calls)
		mu.Unlock()
		if a == 1 && b == 1 && count == 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("prefetch: %d %d (%d URLs)", a, b, count)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestGetAlbumPrefetchRequiresRequestedTracks(t *testing.T) {
	testContext := t.Context()
	s := newServiceFixture(t)
	data := testArtworkPNG(t)
	var mu sync.Mutex
	calls := make(map[string]int)
	rt := artworkTransport(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		calls[req.URL.String()]++
		mu.Unlock()
		return &http.Response{StatusCode: http.StatusOK, Body: ioCloser{bytes.NewReader(data)}, Header: make(http.Header)}, nil
	})
	configureArtworkMigration(t, s.Service, t.TempDir(), rt)
	p := externalAlbumFixture()
	p.ImageURL = "https://i.scdn.co/image/album-cover"
	p.Tracks[0].ImageURL = "https://i.scdn.co/image/album-track"
	p.FetchedAt = time.Now()
	p.NextCheck = time.Now().Add(time.Hour)
	if err := s.store.Put(testContext, "a", p); err != nil {
		t.Fatal(err)
	}
	for _, q := range []music.Query{{Policy: music.LocalOnly, Parts: music.Tracks}, {Parts: music.Metadata}} {
		if _, err := s.Get(testContext, music.ALBUM, externalAlbum, q); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	before := len(calls)
	mu.Unlock()
	if before != 0 {
		t.Fatalf("unexpected album prefetch: %d", before)
	}
	if _, err := s.Get(testContext, music.ALBUM, externalAlbum, music.Query{Parts: music.Metadata | music.Tracks}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(3 * time.Second)
	for {
		mu.Lock()
		count := calls[p.Tracks[0].ImageURL]
		mu.Unlock()
		if count == 1 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("album track artwork not prefetched: %d", count)
		case <-time.After(10 * time.Millisecond):
		}
	}
}
