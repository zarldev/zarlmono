package assets_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/assets"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func latencyFixture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestStoredArtworkBypassesNetworkQuietPeriod(t *testing.T) {
	testContext := t.Context()
	var calls atomic.Int32
	dir := t.TempDir()
	s, err := assets.NewWithConfig(testContext, dir, music.ArtworkPolicy{}, transportFunc(func(*http.Request) (*http.Response, error) { calls.Add(1); return nil, errors.New("unexpected HTTP") }), assets.Config{NetworkQuietPeriod: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// An impossible-to-wait delay makes this deterministic rather than relying
	// on a 150ms wall-clock assertion on a loaded race-test machine.

	id := "https://i.scdn.co/image/stored-latency-fixture"
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, "artwork", fmt.Sprintf("%x.img", sha256.Sum256([]byte(id))))), 0700); err != nil {
		t.Fatal(err)
	}
	var original bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&original, image.NewRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "artwork", fmt.Sprintf("%x.img", sha256.Sum256([]byte(id)))), original.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(testContext, time.Second)
	defer cancel()
	for i := range 2 {
		a, layer, _, err := s.Get(ctx, id, false)
		want := music.Local
		if i == 1 {
			want = music.Memory
		}
		if err != nil || layer != want || !bytes.Equal(a.PNG, original.Bytes()) || calls.Load() != 0 {
			t.Fatalf("local art delayed or fetched: layer=%s err=%v calls=%d", layer, err, calls.Load())
		}
	}
}

func TestCanceledUncachedSelectionNeverStartsHTTP(t *testing.T) {
	testContext := t.Context()
	var calls atomic.Int32
	dir := t.TempDir()
	s, err := assets.NewWithConfig(testContext, dir, music.ArtworkPolicy{}, transportFunc(func(*http.Request) (*http.Response, error) { calls.Add(1); return nil, errors.New("unexpected HTTP") }), assets.Config{NetworkQuietPeriod: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ctx, cancel := context.WithTimeout(testContext, 20*time.Millisecond)
	defer cancel()
	_, _, _, err = s.Get(ctx, "https://i.scdn.co/image/never-hovered-long-enough", false)
	if !errors.Is(err, context.DeadlineExceeded) || calls.Load() != 0 {
		t.Fatalf("canceled quiet period performed HTTP: %v calls=%d", err, calls.Load())
	}
}

func TestDurableCoverArrivingDuringQuietPeriodAvoidsDownload(t *testing.T) {
	testContext := t.Context()
	var calls atomic.Int32
	dir := t.TempDir()
	s, err := assets.NewWithConfig(testContext, dir, music.ArtworkPolicy{}, transportFunc(func(*http.Request) (*http.Response, error) { calls.Add(1); return nil, errors.New("unexpected HTTP") }), assets.Config{NetworkQuietPeriod: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	id := "https://i.scdn.co/image/prefetch-arrival"
	// Populate the disk while a selection is in flight, before its quiet period expires.
	type resultEntry struct {
		art   music.Artwork
		layer music.Layer
		err   error
	}
	result := make(chan resultEntry, 1)
	ctx, cancel := context.WithCancel(testContext)
	done := make(chan struct{})
	go func() {
		defer close(done)
		a, layer, _, err := s.Get(ctx, id, false)
		result <- resultEntry{a, layer, err}
	}()
	defer func() { cancel(); <-done }()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, "artwork", fmt.Sprintf("%x.img", sha256.Sum256([]byte(id))))), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "artwork", fmt.Sprintf("%x.img", sha256.Sum256([]byte(id)))), latencyFixture(t), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case v := <-result:
		if v.err != nil || v.layer != music.Local || len(v.art.PNG) == 0 || calls.Load() != 0 {
			t.Fatalf("new local file ignored: %+v calls=%d", v, calls.Load())
		}
	case <-time.After(time.Second):
		t.Fatal("load failed to finish")
	}
}
