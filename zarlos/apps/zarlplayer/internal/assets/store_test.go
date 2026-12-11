package assets_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"sync/atomic"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/assets"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSharedMemoryDiskAndLocalOnly(t *testing.T) {
	testContext := t.Context()
	var b bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	rt := transportFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Body: ioNopCloser{bytes.NewReader(b.Bytes())}, Header: make(http.Header)}, nil
	})
	dir := t.TempDir()
	id := "https://i.scdn.co/image/abc"
	s, err := assets.New(testContext, dir, music.ArtworkPolicy{}, rt)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = s.Get(testContext, id, true); !os.IsNotExist(err) {
		t.Fatalf("local miss: %v", err)
	}
	a, layer, at, err := s.Get(testContext, id, false)
	if err != nil || layer != music.Provider || at.IsZero() || len(a.PNG) == 0 {
		t.Fatalf("provider: %v %v", layer, err)
	}
	_, layer, _, err = s.Get(testContext, id, true)
	if err != nil || layer != music.Memory {
		t.Fatalf("memory: %v %v", layer, err)
	}
	s.Close()
	s2, err := assets.New(testContext, dir, music.ArtworkPolicy{}, rt)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	_, layer, _, err = s2.Get(testContext, id, true)
	if err != nil || layer != music.Local || calls.Load() != 1 {
		t.Fatalf("disk: %v %v calls=%d", layer, err, calls.Load())
	}
	if assets.ValidURL("http://i.scdn.co/a") || assets.ValidURL("https://evil.example/a") || assets.ValidURL("https://i.scdn.co.evil/a") {
		t.Fatal("unsafe URL accepted")
	}
}
