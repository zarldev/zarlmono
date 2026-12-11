package assets_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/assets"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestPreparedArtworkReopenAndLocalRepair(t *testing.T) {
	testContext := t.Context()
	id := "https://i.scdn.co/image/prepared"
	img := image.NewRGBA(image.Rect(0, 0, 10, 10))
	for y := range 10 {
		for x := range 10 {
			img.Set(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	calls := 0
	rt := transportFunc(func(*http.Request) (*http.Response, error) { calls++; return fixtureResponse(buf.Bytes()), nil })
	s, err := assets.New(testContext, dir, music.ArtworkPolicy{}, rt)
	if err != nil {
		t.Fatal(err)
	}
	a, _, _, err := s.Get(testContext, id, false)
	if err != nil || a.PreparedVersion != 1 || len(a.FallbackRows) != 5 || !strings.Contains(a.FallbackRows[0], "38;2;255;0;0") || !bytes.Equal(a.PNG, buf.Bytes()) {
		t.Fatalf("ingestion: %+v %v", a, err)
	}
	s.Close()
	reopen := func() *assets.Store {
		st, e := assets.New(testContext, dir, music.ArtworkPolicy{}, rt)
		if e != nil {
			t.Fatal(e)
		}
		return st
	}
	s = reopen()
	a, layer, _, err := s.Get(testContext, id, true)
	if err != nil || layer != music.Local || len(a.FallbackRows) != 5 || calls != 1 {
		t.Fatalf("disk hit: %s %v calls=%d", layer, err, calls)
	}
	a.FallbackRows[0] = "mutated"
	a.PNG[0] = 0
	again, _, _, _ := s.Get(testContext, id, true)
	if again.FallbackRows[0] == "mutated" || again.PNG[0] == 0 {
		t.Fatal("mutable cache escaped")
	}
	s.Close()
	// A missing sidecar is repaired once using only the local source bytes.
	if err := os.Remove(filepath.Join(dir, "artwork", fmt.Sprintf("%x.meta.json", sha256.Sum256([]byte(id))))); err != nil {
		t.Fatal(err)
	}
	s = reopen()
	a, layer, _, err = s.Get(testContext, id, true)
	if err != nil || layer != music.Local || calls != 1 || len(a.FallbackRows) != 5 {
		t.Fatalf("legacy migration: %s %v calls=%d", layer, err, calls)
	}
	s.Close()
	s = reopen()
	_, _, _, err = s.Get(testContext, id, true)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	// A malicious escape in metadata is rejected and repaired from the local PNG.
	path := filepath.Join(dir, "artwork", fmt.Sprintf("%x.meta.json", sha256.Sum256([]byte(id))))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]json.RawMessage
	if err = json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	var rows []string
	if err := json.Unmarshal(meta["fallbackRows"], &rows); err != nil {
		t.Fatal(err)
	}
	rows[0] = "\x1b]0;injected\a"
	meta["fallbackRows"], err = json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	s = reopen()
	a, layer, _, err = s.Get(testContext, id, true)
	if err != nil || layer != music.Local || strings.Contains(a.FallbackRows[0], "injected") || calls != 1 {
		t.Fatalf("corrupt metadata: %v %s calls=%d", err, layer, calls)
	}
	s.Close()
}
