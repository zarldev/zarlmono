package mpris

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// Keep at most one owned image, and never accept an unbounded asset from a service.
const maxExportPNG = 8 << 20

type artworkKey struct{ account, track, image string }

// ArtworkExport owns one local cover image in a private directory.
type ArtworkExport struct {
	mu          sync.Mutex
	dir         string
	key         artworkKey
	file        string
	uri         string
	lastAttempt time.Time
	misses      uint
	terminal    bool
	closed      bool
}

// NewArtworkExport creates a cover-image exporter in an owned private directory.
func NewArtworkExport(dir string) *ArtworkExport { return &ArtworkExport{dir: dir} }

// Directory returns the exporter's owned directory.
func (a *ArtworkExport) Directory() string { return a.dir }

// Current returns the published local artwork URI for the playback, invalidating stale artwork.
func (a *ArtworkExport) Current(p music.Playback) string { return a.current(p) }

// Refresh attempts to publish local artwork for the current track.
func (a *ArtworkExport) Refresh(ctx context.Context, svc music.Service) {
	a.refreshAt(ctx, svc, time.Now())
}

// RefreshAt attempts publication at a supplied time, allowing deterministic retry scheduling.
func (a *ArtworkExport) RefreshAt(ctx context.Context, svc music.Service, now time.Time) {
	a.refreshAt(ctx, svc, now)
}

// Close removes the owned artwork directory and prevents further publication.
func (a *ArtworkExport) Close() error { return a.close() }

func keyFor(p music.Playback) artworkKey {
	if p.Track.URI == "" || p.Track.ImageURL == "" {
		return artworkKey{}
	}
	return artworkKey{p.Account, p.Track.URI, p.Track.ImageURL}
}

// current also invalidates an old file on a track, image or account change.
// While local artwork is absent the current track's remote ImageURL remains the
// MPRIS fallback (clients that require file:// simply show no image yet).
func (a *ArtworkExport) current(p music.Playback) string {
	if a == nil {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return ""
	}
	a.reconcile(keyFor(p))
	return a.uri
}

// reconcile requires mu. Only this instance's private directory is ever removed.
func (a *ArtworkExport) reconcile(key artworkKey) {
	if a.key == key {
		return
	}
	if a.file != "" {
		_ = os.Remove(a.file)
	}
	a.file, a.uri = "", ""
	a.key = key
	a.lastAttempt = time.Time{}
	a.misses, a.terminal = 0, false
}

func (a *ArtworkExport) refresh(ctx context.Context, svc music.Service) {
	a.refreshAt(ctx, svc, time.Now())
}

func (a *ArtworkExport) refreshAt(ctx context.Context, svc music.Service, now time.Time) {
	if a == nil || ctx.Err() != nil {
		return
	}
	key := keyFor(svc.Snapshot())
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.reconcile(key)
	delay := time.Second
	for n := uint(1); n < a.misses && delay < 30*time.Second; n++ {
		delay *= 2
	}
	if delay > 30*time.Second {
		delay = 30 * time.Second
	}
	if key.image == "" || a.uri != "" || a.terminal || (a.misses > 0 && now.Sub(a.lastAttempt) < delay) || ctx.Err() != nil {
		a.mu.Unlock()
		return
	}
	a.lastAttempt = now
	a.misses++
	a.mu.Unlock()

	// Never fetch a provider, and never call Get from the DBus getter or under mu.
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	result, err := svc.Get(readCtx, music.ARTWORK, key.image, music.Query{Policy: music.LocalOnly})
	cancel()
	if errors.Is(err, music.ErrInvalidRef) || errors.Is(err, music.ErrUnsupported) {
		a.mu.Lock()
		if !a.closed && a.key == key {
			a.terminal = true
		}
		a.mu.Unlock()
		return
	}
	if err != nil || result.State.State != music.Ready {
		return
	}
	art, ok := result.Value.(music.Artwork)
	if !ok || len(art.PNG) < 8 || len(art.PNG) > maxExportPNG || !bytes.Equal(art.PNG[:8], []byte("\x89PNG\r\n\x1a\n")) {
		return
	}

	// Prepare the private file outside the getter's mutex. Publication is atomic
	// with respect to key changes and close; all unpublished files are removed.
	file, err := os.CreateTemp(a.dir, "cover-*.png") // 0600
	if err != nil {
		return
	}
	filename := file.Name()
	if _, err = file.Write(art.PNG); err == nil {
		err = file.Close()
	} else {
		_ = file.Close()
	}
	if err != nil {
		_ = os.Remove(filename)
		return
	}
	published := false
	defer func() {
		if !published {
			_ = os.Remove(filename)
		}
	}()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.key != key || a.uri != "" || ctx.Err() != nil || keyFor(svc.Snapshot()) != key {
		return
	}
	if a.file != "" {
		_ = os.Remove(a.file)
	}
	a.file = filename
	a.uri = (&url.URL{Scheme: "file", Path: filename}).String()
	published = true
}

func (a *ArtworkExport) close() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	a.key = artworkKey{}
	a.file, a.uri = "", ""
	return os.RemoveAll(a.dir)
}

func (s *Server) publishArtwork() {
	defer close(s.artDone)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		if s.ctx.Err() != nil {
			return
		}
		s.art.refresh(s.ctx, s.service)
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// artworkDir is intentionally private and process-owned, not a shared cache.
func artworkDir() (string, error) {
	dir, err := os.MkdirTemp("", "zarlplayer-mpris-*")
	if err != nil {
		return "", err
	}
	return filepath.Abs(dir)
}
