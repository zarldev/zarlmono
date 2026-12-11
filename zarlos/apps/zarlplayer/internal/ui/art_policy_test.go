package ui_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/assets"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestArtworkCachePolicyValidation(t *testing.T) {
	p, err := music.ValidateArtworkPolicy(music.ArtworkPolicy{})
	if err != nil || p.MaxBytes != 1024<<20 || p.MaxEntries != 8192 {
		t.Fatalf("defaults: %+v, %v", p, err)
	}
	for _, bad := range []music.ArtworkPolicy{
		{MaxBytes: 15 << 20}, {MaxBytes: 8193 << 20},
		{MaxEntries: -1}, {MaxEntries: 65537},
	} {
		if _, err := music.ValidateArtworkPolicy(bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	for _, good := range []music.ArtworkPolicy{{MaxBytes: 16 << 20, MaxEntries: 1}, {MaxBytes: 8192 << 20, MaxEntries: 65536}} {
		if _, err := music.ValidateArtworkPolicy(good); err != nil {
			t.Fatalf("rejected %+v: %v", good, err)
		}
	}
}

type artPolicyOfflineTransport struct{ calls int }

func (tr *artPolicyOfflineTransport) RoundTrip(*http.Request) (*http.Response, error) {
	tr.calls++
	return nil, errors.New("fixture forbids CDN")
}

func TestArtworkDiskRejectsCorruptAndNonImage(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "artwork")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	pngBytes := artPolicyFixturePNG(t)
	for _, raw := range [][]byte{[]byte("<svg xmlns='http://www.w3.org/2000/svg'></svg>"), []byte("<html>not art</html>"), []byte("ID3 audio"), pngBytes[:30]} {
		url := "https://i.scdn.co/image/rejected"
		key := fmt.Sprintf("%x.img", sha256.Sum256([]byte(url)))
		if err := os.WriteFile(filepath.Join(folder, key), raw, 0600); err != nil {
			t.Fatal(err)
		}
		transport := &artPolicyOfflineTransport{}
		store, err := assets.New(t.Context(), dir, music.DefaultArtworkPolicy, transport)
		if err != nil {
			t.Fatal(err)
		}
		got, _, _, getErr := store.Get(t.Context(), url, true)
		store.Close()
		if getErr == nil || len(got.PNG) != 0 || transport.calls != 0 {
			t.Fatalf("rendered invalid cache bytes or fetched CDN: err=%v bytes=%d calls=%d", getErr, len(got.PNG), transport.calls)
		}
	}
}
