package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const trackMetadataTTL = 7 * 24 * time.Hour

// resolveTrackBatch remains the PreferLocal callback for native context reads.
func (s *Service) resolveTrackBatch(caller context.Context, uris []string) ([]music.Track, error) {
	return s.resolveTrackBatchWithPolicy(caller, uris, music.PreferLocal)
}

// resolveTrackBatchWithPolicy owns provider admission and durable metadata writes.
func (s *Service) resolveTrackBatchWithPolicy(caller context.Context, uris []string, policy music.ReadPolicy) ([]music.Track, error) {
	ctx, release, err := s.metadataReadContext(caller)
	if err != nil {
		return nil, err
	}
	defer release()
	unique := make([]string, 0, len(uris))
	seen := make(map[string]bool, len(uris))
	for _, uri := range uris {
		if !s.validTrack(uri) {
			return nil, fmt.Errorf("invalid track URI: %q", uri)
		}
		if !seen[uri] {
			seen[uri] = true
			unique = append(unique, uri)
		}
	}
	if len(unique) > 1000 {
		return nil, errors.New("track metadata exceeds 1000-track limit")
	}
	select {
	case s.metadataGate <- struct{}{}:
		defer func() { <-s.metadataGate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	s.mu.Lock()
	account := s.account
	s.mu.Unlock()
	if !s.cacheIdentity(account) {
		return nil, ErrLibraryNotConnected
	}
	if len(unique) == 0 {
		return []music.Track{}, nil
	}
	now := time.Now()
	known := make(map[string]music.CachedTrack, len(unique))
	lookup := make([]string, 0, len(unique))
	s.mu.Lock()
	for _, uri := range unique {
		if d, ok := s.trackDetails[account+"|"+uri]; ok && !d.Track.MetadataCheckedAt.IsZero() {
			known[uri] = music.CachedTrack{Track: music.CloneTrack(d.Track), CheckedAt: d.Track.MetadataCheckedAt}
		}
		if c, ok := known[uri]; !ok || policy == music.Revalidate || !now.Before(c.CheckedAt.Add(trackMetadataTTL)) {
			lookup = append(lookup, uri)
		}
	}
	s.mu.Unlock()
	if len(lookup) > 0 {
		cached, err := s.store.GetTrackMetadata(ctx, account, lookup)
		if err != nil {
			return nil, fmt.Errorf("load track metadata: %w", err)
		}
		for uri, c := range cached {
			if old, ok := known[uri]; !ok || c.CheckedAt.After(old.CheckedAt) {
				known[uri] = c
			}
		}
	}
	missing := make([]string, 0, len(unique))
	for _, uri := range unique {
		c, ok := known[uri]
		if policy != music.LocalOnly && (!ok || policy == music.Revalidate || c.CheckedAt.IsZero() || !now.Before(c.CheckedAt.Add(trackMetadataTTL))) {
			missing = append(missing, uri)
		}
	}
	fetched := make(map[string]music.CachedTrack, len(missing))
	var fetchErr error
	if len(missing) > 0 && !s.providerIdentity(account) {
		fetchErr = ErrLibraryNotConnected
	}
	provider, supportsRaw := s.engine.(interface {
		FetchTrackMetadata(context.Context, []string) ([]music.Track, error)
	})
	if len(missing) > 0 && !supportsRaw && fetchErr == nil {
		fetchErr = errors.New("track metadata: no provider")
	}
	for start := 0; fetchErr == nil && start < len(missing); start += 50 {
		end := min(start+50, len(missing))
		batch, err := provider.FetchTrackMetadata(ctx, missing[start:end])
		if err != nil {
			fetchErr = err
			break
		}
		objects := make([]music.Track, 0, end-start)
		for i, uri := range missing[start:end] {
			if i >= len(batch) || batch[i].URI != uri {
				fetchErr = errors.New("incomplete track metadata response")
				break
			}
			t := music.CloneTrack(batch[i])
			t.AddedAt = time.Time{}
			t.MetadataCheckedAt = time.Time{}
			objects = append(objects, t)
		}
		if fetchErr != nil {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		stamp := time.Now()
		if err := s.store.PutTrackMetadata(ctx, account, objects, stamp); err != nil {
			fetchErr = fmt.Errorf("save track metadata: %w", err)
			break
		}
		for _, t := range objects {
			t.MetadataCheckedAt = stamp
			fetched[t.URI] = music.CachedTrack{Track: t, CheckedAt: stamp}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if fetchErr != nil {
		for _, uri := range unique {
			if _, ok := known[uri]; !ok {
				return nil, fetchErr
			}
		}
		fetched = nil // A failed context may return complete stale data, never partial updates.
	}
	if !s.cacheIdentity(account) {
		return nil, ErrLibraryNotConnected
	}
	resolved := make(map[string]music.Track, len(unique))
	for _, uri := range unique {
		c, ok := fetched[uri]
		if !ok {
			c, ok = known[uri]
		}
		if !ok {
			return nil, errors.New("incomplete track metadata")
		}
		track := music.CloneTrack(c.Track)
		track.AddedAt = time.Time{}
		track.MetadataCheckedAt = c.CheckedAt
		resolved[uri] = track
		// Only successful durable writes or previously cached objects enter RAM.
		if _, updated := fetched[uri]; updated {
			s.invalidateResult(account, music.TRACK, uri)
		}
		s.rememberTrackMetadata(account, track)
	}
	tracks := make([]music.Track, 0, len(uris))
	for _, uri := range uris {
		tracks = append(tracks, music.CloneTrack(resolved[uri]))
	}
	if policy == music.Revalidate {
		return tracks, fetchErr // usable stale data still carries the refresh failure to Get
	}
	return tracks, nil
}

func (s *Service) rememberTrackMetadata(account string, track music.Track) {
	s.mu.Lock()
	if s.closed || s.account != account {
		s.mu.Unlock()
		return
	}
	if s.trackDetails == nil {
		s.trackDetails = make(map[string]music.TrackDetails)
	}
	key := account + "|" + track.URI
	d := s.trackDetails[key]
	if d.Track.MetadataCheckedAt.After(track.MetadataCheckedAt) {
		s.mu.Unlock()
		return
	}
	track = music.CloneTrack(track)
	track.AddedAt = time.Time{} // membership belongs to the playback context, not the object
	d.Track = track
	d.Artists = append([]music.Artist(nil), track.Artists...)
	d.Album = music.Album{}
	if track.Album != "" || track.AlbumURI != "" {
		d.Album = music.Album{ID: track.AlbumURI, Name: track.Album, Label: track.Label, Released: track.Released, ImageURL: track.ImageURL}
	}
	if d.Artwork.Ref.ID != track.ImageURL {
		d.Artwork = music.ArtworkComponent{}
		if track.ImageURL != "" && validAlbumImage(track.ImageURL) {
			if ref, err := (music.Ref{Kind: music.ARTWORK, ID: track.ImageURL}).Canonical(); err == nil {
				d.Artwork = music.ArtworkComponent{Ref: ref, State: music.Pending}
			}
		}
	}
	if len(s.trackDetails) >= 64 {
		if _, ok := s.trackDetails[key]; !ok {
			for k := range s.trackDetails {
				delete(s.trackDetails, k)
				break
			}
		}
	}
	s.trackDetails[key] = d
	s.mu.Unlock()
	// Get memo uses albumMu; never acquire it while holding s.mu.
	s.invalidateResult(account, music.TRACK, track.URI)
	s.invalidateRelatedTrackResults(account, track.URI)
}

// invalidateRelatedTrackResults removes only memoized containers carrying this
// account's track; their durable context rows remain unchanged.
func (s *Service) invalidateRelatedTrackResults(account, uri string) {
	s.albumMu.Lock()
	defer s.albumMu.Unlock()
	prefix := account + "|"
	for key, result := range s.resourceResults {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		var tracks []music.Track
		switch value := result.Value.(type) {
		case music.Album:
			tracks = value.Tracks
		case music.PlaylistDetails:
			tracks = value.Playlist.Tracks
		default:
			continue
		}
		for _, track := range tracks {
			if track.URI == uri {
				delete(s.resourceResults, key)
				break
			}
		}
	}
	order := s.resourceOrder[:0]
	for _, key := range s.resourceOrder {
		if _, ok := s.resourceResults[key]; ok {
			order = append(order, key)
		}
	}
	s.resourceOrder = order
}
