package mpris_test

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/mpris"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

var pngBytes = []byte("\x89PNG\r\n\x1a\nlocal artwork")

const maxExportPNG = 8 << 20

type artworkService struct {
	*fakeService
	artMu   sync.Mutex
	data    []byte
	calls   int
	gate    chan struct{}
	getErr  error
	entered chan struct{}
}

func (f *artworkService) Get(ctx context.Context, k music.Kind, id string, q music.Query) (music.Result, error) {
	if k != music.ARTWORK || q.Policy != music.LocalOnly || q.Parts != 0 || id != f.Snapshot().Track.ImageURL {
		panic("unexpected artwork request or non-local policy")
	}
	f.artMu.Lock()
	f.calls++
	data := append([]byte(nil), f.data...)
	gate, entered, getErr := f.gate, f.entered, f.getErr
	f.artMu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return music.Result{}, ctx.Err()
		}
	}
	if getErr != nil {
		return music.Result{}, getErr
	}
	if len(data) == 0 {
		return music.Result{}, os.ErrNotExist
	}
	return music.Result{Value: music.Artwork{PNG: data}, State: music.ReadState{State: music.Ready}}, nil
}
func newArtworkTest(t *testing.T) (*mpris.ArtworkExport, *artworkService) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "dir with spaces")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	a := mpris.NewArtworkExport(dir)
	t.Cleanup(func() {
		if err := a.Close(); err != nil {
			t.Error(err)
		}
	})
	f := &artworkService{fakeService: &fakeService{state: music.Playback{Account: "one", Track: music.Track{URI: "track:a", ImageURL: "https://example.org/a"}}}}
	return a, f
}
func (f *artworkService) setAccount(account string) {
	f.mu.Lock()
	f.state.Account = account
	f.mu.Unlock()
}
func (f *artworkService) setTrack(uri string) { f.mu.Lock(); f.state.Track.URI = uri; f.mu.Unlock() }
func (f *artworkService) setImage(image string) {
	f.mu.Lock()
	f.state.Track.ImageURL = image
	f.mu.Unlock()
}
func (f *artworkService) setData(data []byte) { f.artMu.Lock(); f.data = data; f.artMu.Unlock() }
func (f *artworkService) callCount() int      { f.artMu.Lock(); defer f.artMu.Unlock(); return f.calls }

func TestArtworkReadyTransitionAndURI(t *testing.T) {
	a, f := newArtworkTest(t)
	f.setData(pngBytes)
	a.Refresh(t.Context(), f)
	uri := a.Current(f.Snapshot())
	if !strings.Contains(uri, "%20") || !strings.HasPrefix(uri, "file://") {
		t.Fatalf("unsafe URI %q", uri)
	}
	u, err := url.Parse(uri)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(u.Path)
	if err != nil || string(b) != string(pngBytes) {
		t.Fatalf("image %q: %v", b, err)
	}
	info, err := os.Stat(u.Path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("file permissions: %v %v", info, err)
	}
	dirInfo, err := os.Stat(a.Directory())
	if err != nil || dirInfo.Mode().Perm() != 0700 {
		t.Fatalf("directory permissions: %v %v", dirInfo, err)
	}
	f.setAccount("two")
	if got := a.Current(f.Snapshot()); got != "" {
		t.Fatalf("account leaked %q", got)
	}
	if _, err := os.Stat(u.Path); !os.IsNotExist(err) {
		t.Fatalf("old file remains: %v", err)
	}
	a.Refresh(t.Context(), f)
	if next := a.Current(f.Snapshot()); next == "" || next == uri {
		t.Fatalf("new account uri %q", next)
	}
	f.setTrack("track:b")
	if got := a.Current(f.Snapshot()); got != "" {
		t.Fatalf("track leaked %q", got)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.Directory()); !os.IsNotExist(err) {
		t.Fatalf("directory remains: %v", err)
	}
}
func TestArtworkMissRetryAndBound(t *testing.T) {
	a, f := newArtworkTest(t)
	now := time.Now()
	a.RefreshAt(t.Context(), f, now)
	if a.Current(f.Snapshot()) != "" {
		t.Fatal("miss published")
	}
	f.setData(pngBytes)
	a.RefreshAt(t.Context(), f, now.Add(500*time.Millisecond))
	if a.Current(f.Snapshot()) != "" {
		t.Fatal("retry was not bounded")
	}
	a.RefreshAt(t.Context(), f, now.Add(time.Second))
	if a.Current(f.Snapshot()) == "" {
		t.Fatal("cache completion not published")
	}
	f.setImage("https://example.org/huge")
	a.Current(f.Snapshot())
	huge := make([]byte, maxExportPNG+1)
	copy(huge, pngBytes[:8])
	f.setData(huge)
	a.RefreshAt(t.Context(), f, now.Add(2*time.Second))
	if a.Current(f.Snapshot()) != "" {
		t.Fatal("oversized image published")
	}
	files, err := os.ReadDir(a.Directory())
	if err != nil || len(files) != 0 {
		t.Fatalf("unbounded files: %v %v", files, err)
	}
}
func waitArtworkRead(t *testing.T, f *artworkService) {
	t.Helper()
	select {
	case <-f.entered:
	case <-time.After(time.Second):
		t.Fatal("read not started")
	}
}
func TestArtworkLateCompletionAndCancel(t *testing.T) {
	a, f := newArtworkTest(t)
	f.setData(pngBytes)
	f.gate = make(chan struct{})
	f.entered = make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); <-done })
	go func() { defer close(done); a.Refresh(ctx, f) }()
	waitArtworkRead(t, f)
	f.setAccount("two")
	a.Current(f.Snapshot())
	close(f.gate)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("read not joined")
	}
	if a.Current(f.Snapshot()) != "" {
		t.Fatal("late image leaked")
	}
	cancel()
	if files, err := os.ReadDir(a.Directory()); err != nil || len(files) != 0 {
		t.Fatalf("late files: %v %v", files, err)
	}
}
func TestArtworkMetadataFallbackAndLocal(t *testing.T) {
	f := &artworkService{fakeService: &fakeService{state: music.Playback{Account: "one", Track: music.Track{URI: "track:a", ImageURL: "https://example.org/a"}}}}
	s := startTestServer(t, f)
	get := func() string {
		t.Helper()
		v, err := s.Get("org.mpris.MediaPlayer2.Player", "Metadata")
		if err != nil {
			t.Fatal(err)
		}
		return v.Value().(map[string]dbus.Variant)["mpris:artUrl"].Value().(string)
	}
	if got := get(); got != "https://example.org/a" {
		t.Fatalf("remote fallback %q", got)
	}
	f.setData(pngBytes)
	deadline := time.After(2 * time.Second)
	for {
		if got := get(); strings.HasPrefix(got, "file://") {
			break
		}
		select {
		case <-deadline:
			t.Fatal("local image not published")
		case <-time.After(20 * time.Millisecond):
		}
	}
	f.setImage("https://example.org/b")
	if got := get(); got != "https://example.org/b" {
		t.Fatalf("old cover leaked %q", got)
	}
}
func TestArtworkWorkerCancellationAndCleanup(t *testing.T) {
	f := &artworkService{fakeService: &fakeService{state: music.Playback{Track: music.Track{URI: "track:a", ImageURL: "https://example.org/a"}}}, data: pngBytes, gate: make(chan struct{}), entered: make(chan struct{}, 1)}
	s := startTestServer(t, f)
	waitArtworkRead(t, f)
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("artwork cache read did not stop on shutdown")
	}
}
func TestArtworkBackoffAndTerminalKey(t *testing.T) {
	a, f := newArtworkTest(t)
	now := time.Now()
	for want := 1; want <= 4; want++ {
		a.RefreshAt(t.Context(), f, now)
		if got := f.callCount(); got != want {
			t.Fatalf("calls = %d, want %d", got, want)
		}
		a.RefreshAt(t.Context(), f, now)
		if got := f.callCount(); got != want {
			t.Fatalf("unbounded retry: %d", got)
		}
		if want >= 2 {
			a.RefreshAt(t.Context(), f, now.Add(1500*time.Millisecond))
			if got := f.callCount(); got != want {
				t.Fatalf("exponential backoff skipped after %d misses", want)
			}
		}
		now = now.Add(time.Minute)
	}
	f.artMu.Lock()
	f.getErr = music.ErrInvalidRef
	f.artMu.Unlock()
	a.RefreshAt(t.Context(), f, now)
	calls := f.callCount()
	a.RefreshAt(t.Context(), f, now.Add(time.Minute))
	if f.callCount() != calls {
		t.Fatal("terminal key retried")
	}
	f.artMu.Lock()
	f.getErr = nil
	f.artMu.Unlock()
	f.setData(pngBytes)
	f.setImage("https://example.org/new")
	a.RefreshAt(t.Context(), f, now.Add(2*time.Minute))
	if a.Current(f.Snapshot()) == "" {
		t.Fatal("new key not retried")
	}
}
func TestArtworkCloseDuringRead(t *testing.T) {
	a, f := newArtworkTest(t)
	f.setData(pngBytes)
	f.gate = make(chan struct{})
	f.entered = make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); <-done })
	go func() { defer close(done); a.Refresh(ctx, f) }()
	waitArtworkRead(t, f)
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	close(f.gate)
	<-done
	if got := a.Current(f.Snapshot()); got != "" {
		t.Fatalf("closed export exposed %q", got)
	}
	a.Refresh(t.Context(), f)
	if _, err := os.Stat(a.Directory()); !os.IsNotExist(err) {
		t.Fatalf("closed directory recreated: %v", err)
	}
}
