package playback

import (
	"context"
	"errors"

	librespot "github.com/devgianlu/go-librespot"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// metadataContext binds library work to both its caller and the owned session.
// It does not hold the audio-command mutex while network/cooldown work waits.
func (e *Engine) metadataContext(ctx context.Context) (context.Context, func()) {
	linked, cancel := context.WithCancel(ctx)
	e.mu.RLock()
	run := e.run
	closed := e.closed
	e.mu.RUnlock()
	if closed {
		cancel()
	}
	if run == nil {
		return linked, cancel
	}
	stop := context.AfterFunc(run, cancel)
	return linked, func() { stop(); cancel() }
}

// CheckVersion performs one context-version request and no item metadata fetches.
func (e *Engine) CheckVersion(ctx context.Context, uri string) (string, error) {
	ctx, release := e.metadataContext(ctx)
	defer release()
	e.meta.Lock()
	defer e.meta.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	id, err := librespot.SpotifyIdFromUri(uri)
	if err != nil {
		return "", errors.New("invalid Spotify URI")
	}
	if id.Type() != librespot.SpotifyIdTypePlaylist {
		return "", nil
	}
	e.mu.RLock()
	s := e.session
	closed := e.closed
	e.mu.RUnlock()
	if closed {
		return "", errors.New("engine closed")
	}
	if s == nil {
		return "", errNotConnected
	}
	resolved, err := s.Spclient().PlaylistContext(ctx, *id)
	if err != nil {
		return "", err
	}
	return resolved.GetMetadata()["playlist.revision"], nil
}

// ValidatePlaylistRevision rejects a missing revision without conflating it with
// an edit, and rejects changed revisions before publishing a playlist snapshot.
func ValidatePlaylistRevision(before, after string) error {
	if before == "" || after == "" {
		return music.ErrPlaylistRevisionUnavailable
	}
	if before != after {
		return music.ErrPlaylistChanged
	}
	return nil
}
