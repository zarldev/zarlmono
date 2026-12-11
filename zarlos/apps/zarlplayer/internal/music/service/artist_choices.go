package service

import (
	"context"
	"errors"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

var ErrArtistChoicesUnavailable = errors.New("artist credits unavailable; connect to load track metadata")

// ArtistChoices is a compatibility adapter over the canonical track read boundary.
func (s *Service) ArtistChoices(ctx context.Context, selected music.Track) ([]music.Artist, error) {
	if !s.validTrack(selected.URI) {
		return nil, errors.New("invalid track URI")
	}
	read := func(policy music.ReadPolicy) ([]music.Artist, error) {
		result, err := s.Get(ctx, music.TRACK, selected.URI, music.Query{Parts: music.Metadata, Policy: policy})
		if err != nil {
			return nil, err
		}
		details, ok := result.Value.(music.TrackDetails)
		if !ok || details.Track.URI != selected.URI {
			return nil, ErrArtistChoicesUnavailable
		}
		return music.VerifiedArtists(details.Track.Artists), nil
	}
	credits, err := read(music.PreferLocal)
	if err != nil {
		return nil, err
	}
	if len(credits) != 0 {
		return credits, nil
	}
	credits, err = read(music.Revalidate) // Repair an older cached row without credits once.
	if err != nil {
		return nil, err
	}
	if len(credits) == 0 {
		return nil, ErrArtistChoicesUnavailable
	}
	return credits, nil
}
