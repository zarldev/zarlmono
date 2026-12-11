package service

import (
	"context"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// projectLocalTracks joins context membership with the account's verified object
// metadata. Context timestamps and membership are never object verification.
func (s *Service) projectLocalTracks(ctx context.Context, account string, tracks []music.Track) ([]music.Track, error) {
	uris := make([]string, 0, len(tracks))
	for _, t := range tracks {
		if s.validTrack(t.URI) {
			uris = append(uris, t.URI)
		}
	}
	objects, err := s.store.GetTrackMetadata(ctx, account, uris)
	if err != nil {
		return nil, err
	}
	out := music.CloneTracks(tracks)
	for i := range out {
		entry := &out[i]
		object, ok := objects[entry.URI]
		if !ok || object.Track.URI != entry.URI || (!entry.MetadataCheckedAt.IsZero() && object.CheckedAt.Before(entry.MetadataCheckedAt)) {
			continue
		}
		canonical := object.Track
		if canonical.Title != "" {
			entry.Title = canonical.Title
		}
		if canonical.Artist != "" {
			entry.Artist = canonical.Artist
		}
		if len(canonical.Artists) != 0 {
			entry.Artists = append([]music.Artist(nil), canonical.Artists...)
		}
		if canonical.Album != "" {
			entry.Album = canonical.Album
		}
		if canonical.AlbumURI != "" {
			entry.AlbumURI = canonical.AlbumURI
		}
		if canonical.Label != "" {
			entry.Label = canonical.Label
		}
		if canonical.Released != "" {
			entry.Released = canonical.Released
		}
		if canonical.ImageURL != "" {
			entry.ImageURL = canonical.ImageURL
		}
		if canonical.DurationMS > 0 {
			entry.DurationMS = canonical.DurationMS
		}
		entry.MetadataCheckedAt = object.CheckedAt
	}
	return out, nil
}
