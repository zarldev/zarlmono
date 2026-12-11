package ui_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestPreviewRAMNavigationAndSharedURL(t *testing.T) {
	var p ui.ArtworkPreviewCache
	calls := 0
	tracks := []struct{ title, url string }{{"First", "A"}, {"Second", "B"}, {"Shared", "A"}}
	selectTrack := func(i int) (string, music.Artwork) {
		t.Helper()
		track := tracks[i]
		a, hit := p.Find(track.url)
		if !hit {
			calls++
			p.Store(music.Artwork{ID: track.url, PNG: swapPNG(uint8(i + 31)), Width: 2, Height: 2})
			a, _ = p.Find(track.url)
		}
		return track.title, a
	}
	for _, index := range []int{0, 1, 2, 0} {
		title, a := selectTrack(index)
		if title != tracks[index].title || a.ID != tracks[index].url {
			t.Fatalf("stale metadata/artwork for %d: %q %+v", index, title, a)
		}
	}
	if calls != 2 {
		t.Fatalf("RAM reuse: loads=%d", calls)
	}
}

func TestPreviewCacheBoundsAndNegativeTTL(t *testing.T) {
	var p ui.ArtworkPreviewCache
	for i := range 70 {
		p.Store(music.Artwork{ID: strconv.Itoa(i), PNG: []byte{1}})
	}
	u := p.Usage()
	if u.Entries != 64 || u.RawBytes != 64 {
		t.Fatalf("entry limit: %+v", u)
	}
	if _, ok := p.Find("0"); ok {
		t.Fatal("oldest survived")
	}
	for i := range 40 {
		p.Store(music.Artwork{ID: fmt.Sprintf("large%d", i), PNG: make([]byte, 1<<20)})
	}
	u = p.Usage()
	if u.RawBytes > 32<<20 || u.Entries > 64 {
		t.Fatalf("byte limit: %+v", u)
	}
	if _, ok := p.Find("large39"); !ok {
		t.Fatal("latest artwork evicted")
	}
}

func TestPreviewFailureHasNoUITTL(t *testing.T) {
	var p ui.ArtworkPreviewCache
	p.Store(music.Artwork{ID: "missing"})
	if u := p.Usage(); u.Entries != 0 || u.RawBytes != 0 {
		t.Fatalf("failed artwork entered presentation LRU: %+v", u)
	}
	if _, ok := p.Find("missing"); ok {
		t.Fatal("failed artwork cached")
	}
	p.Store(music.Artwork{ID: "ready", PNG: []byte{1}})
	if _, ok := p.Find("ready"); !ok {
		t.Fatal("positive presentation cache expired")
	}
}

func TestPreviewNativeFullPNGAndVisibility(t *testing.T) {
	pixels := swapPNG(31)
	a := music.Artwork{ID: "A", PNG: pixels, Width: 400, Height: 200, PreparedVersion: 1, FallbackRows: []string{"one", "two", "three", "four", "five"}}
	var p ui.ArtworkPreviewCache
	p.Store(a)
	original := append([]byte(nil), pixels...)
	a.PNG[0] ^= 0xff
	stored, ok := p.Find("A")
	if !ok || !bytes.Equal(stored.PNG, original) {
		t.Fatal("artwork changed or input aliased")
	}
	stored.PNG[0] ^= 0xff
	again, _ := p.Find("A")
	if !bytes.Equal(again.PNG, original) {
		t.Fatal("Find exposed mutable PNG")
	}
	p.Prepare("A", 16)
	frame, placement := p.Commands("A", 16)
	if !strings.Contains(frame, base64.StdEncoding.EncodeToString(original)[:60]) || !strings.Contains(placement, "c=10,r=3") {
		t.Fatalf("not original PNG or fit: %q", placement)
	}
	before := p.Usage()
	if f, q := p.Commands("A", 16); f != frame || q != placement || p.Usage() != before {
		t.Fatal("read changed cache state")
	}
	if f, q := p.Commands("A", 17); f != "" || q != "" {
		t.Fatal("stale geometry exposed")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), &driverService{}, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	var output bytes.Buffer
	graphics := session.AttachGraphics(&output)
	graphics.PublishImages("", "", frame, placement, "native")
	if _, err := graphics.WriteString("\x1b[?1049hnative"); err != nil {
		t.Fatal(err)
	}
	assertSwapFrame(t, output.String(), original)
	output.Reset()
	graphics.PublishImages("", "", "", "", "hidden")
	if _, err := graphics.WriteString("hidden"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "a=p,i=") {
		t.Fatal("hidden preview retained placement")
	}
}

func TestPreviewNativeCommandsBuiltOncePerEntryGeometry(t *testing.T) {
	var p ui.ArtworkPreviewCache
	for _, url := range []string{"A", "B"} {
		p.Store(music.Artwork{ID: url, PNG: swapPNG(31), Width: 2, Height: 2})
	}
	p.Prepare("A", 16)
	if u := p.Usage(); u.CommandBuilds != 1 {
		t.Fatalf("initial build count %+v", u)
	}
	frame, _ := p.Commands("A", 16)
	for range 50 {
		p.Commands("A", 16)
		p.Prepare("A", 16)
	}
	if p.Usage().CommandBuilds != 1 {
		t.Fatal("same geometry rebuilt native frame")
	}
	p.Prepare("B", 16)
	if p.Usage().CommandBuilds != 2 {
		t.Fatal("B did not build once")
	}
	if f, _ := p.Commands("A", 16); f != frame || p.Usage().CommandBuilds != 2 {
		t.Fatal("A revisit did not reuse commands")
	}
	if f, _ := p.Commands("A", 17); f != "" {
		t.Fatal("stale geometry exposed before preparation")
	}
	p.Prepare("A", 17)
	if p.Usage().CommandBuilds != 3 {
		t.Fatal("resize did not rebuild exactly once")
	}
	for range 50 {
		p.Prepare("A", 17)
		p.Commands("A", 17)
	}
	if u := p.Usage(); u.CommandBuilds != 3 || u.CommandBytes > 48<<20 {
		t.Fatalf("unchanged geometry rebuilt or budget exceeded: %+v", u)
	}
	for i := range 65 {
		p.Store(music.Artwork{ID: fmt.Sprintf("new%d", i), PNG: []byte{1}})
	}
	if _, ok := p.Find("A"); ok || p.Usage().CommandBytes != 0 {
		t.Fatal("LRU eviction retained native commands")
	}
}
