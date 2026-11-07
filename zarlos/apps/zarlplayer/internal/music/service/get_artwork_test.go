package service_test

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"net/http"
	"os"
	"sync/atomic"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type artworkTransport func(*http.Request) (*http.Response, error)

func (f artworkTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
func TestGetArtworkOneSourceForMultipleCallers(t *testing.T) {
	testContext := t.Context()
	s := newServiceFixture(t)
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 3, 4))); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	rt := artworkTransport(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Body: ioCloser{bytes.NewReader(data.Bytes())}, Header: make(http.Header)}, nil
	})
	configureArtworkMigration(t, s.Service, t.TempDir(), rt)
	id := "https://i.scdn.co/image/asset"
	if _, err := s.Get(testContext, music.ARTWORK, id, music.Query{Policy: music.LocalOnly}); !os.IsNotExist(err) {
		t.Fatalf("local miss: %v", err)
	}
	for i := range 3 {
		r, err := s.Get(testContext, music.ARTWORK, id, music.Query{})
		if err != nil {
			t.Fatal(err)
		}
		a := r.Value.(music.Artwork)
		if a.ID != id || a.Width != 3 || a.Height != 4 || r.State.State != music.Ready || r.State.VerifiedAt.IsZero() {
			t.Fatalf("result: %+v", r)
		}
		if i == 0 && r.State.Layer != music.Provider || i > 0 && r.State.Layer != music.Memory {
			t.Fatalf("layer %d: %s", i, r.State.Layer)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("HTTP calls: %d", calls.Load())
	}
}

func TestLocalArtworkMissDoesNotLogOrFetch(t *testing.T) {
	testContext := t.Context()
	s := newServiceFixture(t)
	var calls atomic.Int32
	configureArtworkMigration(t, s.Service, t.TempDir(), artworkTransport(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, errors.New("unexpected HTTP")
	}))
	id := "https://i.scdn.co/image/not-cached"
	for range 3 {
		if _, err := s.Get(testContext, music.ARTWORK, id, music.Query{Policy: music.LocalOnly}); !os.IsNotExist(err) {
			t.Fatalf("cache probe: %v", err)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("HTTP calls: %d", calls.Load())
	}
	logs, err := s.Get(testContext, music.LOGS, "runtime", music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range logs.Value.(music.LogDetails).Entries {
		if entry.Operation == "get artwork" {
			t.Fatalf("cache miss diagnostic: %+v", entry)
		}
	}
	// The same missing asset is still diagnostic for a non-local retrieval.
	if _, err := s.Get(testContext, music.ARTWORK, id, music.Query{}); err == nil {
		t.Fatal("provider error unexpectedly suppressed")
	}
	logs, err = s.Get(testContext, music.LOGS, "runtime", music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range logs.Value.(music.LogDetails).Entries {
		found = found || entry.Operation == "get artwork" && entry.Level == "warning"
	}
	if !found || calls.Load() == 0 {
		t.Fatalf("provider failure not recorded: logs=%+v calls=%d", logs.Value, calls.Load())
	}
}

type ioCloser struct{ *bytes.Reader }

func (ioCloser) Close() error { return nil }
