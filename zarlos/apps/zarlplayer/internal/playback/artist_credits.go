package playback

import (
	"context"
	"errors"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

var errArtistCreditsUnavailable = errors.New("artist credits unavailable")

// ResolveArtistCredits returns verified native per-track credits, never name-based guesses.
func (e *Engine) ResolveArtistCredits(ctx context.Context, trackURI string) (music.Track, error) {
	if !music.ValidSpotifyURI(trackURI, "track") {
		return music.Track{}, errors.New("invalid Spotify track URI")
	}
	ctx, release := e.metadataContext(ctx)
	defer release()
	e.mu.RLock()
	ready, session, closed := e.state.Ready, e.session, e.closed
	e.mu.RUnlock()
	if closed || !ready || session == nil {
		return music.Track{}, errNotConnected
	}
	tracks, err := e.fetchTracks(ctx, session.Spclient(), []string{trackURI})
	if err != nil {
		return music.Track{}, err
	}
	if len(tracks) != 1 || tracks[0].URI != trackURI {
		return music.Track{}, errArtistCreditsUnavailable
	}
	track := tracks[0]
	track.Artists = music.VerifiedArtists(track.Artists)
	if len(track.Artists) == 0 {
		return music.Track{}, errArtistCreditsUnavailable
	}
	return track, nil
}
