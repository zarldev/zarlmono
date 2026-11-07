package playback

import (
	"context"
	"errors"
	"fmt"

	ext "github.com/devgianlu/go-librespot/proto/spotify/extendedmetadata"
	metadata "github.com/devgianlu/go-librespot/proto/spotify/metadata"
	"github.com/devgianlu/go-librespot/spclient"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// DecodeTrackMetadataBatch requires every requested entity before publishing any results.
func DecodeTrackMetadataBatch(uris []string, response *ext.BatchedExtensionResponse) (map[string]music.Track, error) {
	expected := make(map[string]bool, len(uris))
	for _, uri := range uris {
		expected[uri] = true
	}
	got := make(map[string]music.Track, len(uris))
	for _, group := range response.GetExtendedMetadata() {
		if group.GetExtensionKind() != ext.ExtensionKind_TRACK_V4 {
			continue
		}
		for _, entry := range group.GetExtensionData() {
			uri := entry.GetEntityUri()
			if !expected[uri] {
				continue
			}
			if entry.GetHeader().GetStatusCode() != 200 || entry.GetExtensionData() == nil {
				return nil, fmt.Errorf("track metadata unavailable: %s", uri)
			}
			var track metadata.Track
			if err := entry.GetExtensionData().UnmarshalTo(&track); err != nil {
				return nil, fmt.Errorf("decode track metadata: %w", err)
			}
			got[uri] = TrackFromMetadata(uri, &track)
		}
	}
	if len(got) != len(expected) {
		return nil, errors.New("incomplete track metadata response")
	}
	return got, nil
}

// SetTrackResolver installs the application-owned metadata path before connecting.
func (e *Engine) SetTrackResolver(resolve func(context.Context, []string) ([]music.Track, error)) error {
	if resolve == nil {
		return errors.New("nil track resolver")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.session != nil {
		return errors.New("track resolver must be configured before connect")
	}
	e.trackResolver = resolve
	return nil
}

// TrackMetadataProvider supplies native batched metadata reads.
type TrackMetadataProvider interface {
	ExtendedMetadata(context.Context, *ext.BatchedEntityRequest) (*ext.BatchedExtensionResponse, error)
}

// fetchTracks delegates before acquiring the metadata lock; the callback may read
// application storage and must never recursively call Resolve.
func (e *Engine) fetchTracks(ctx context.Context, sp *spclient.Spclient, uris []string) ([]music.Track, error) {
	e.mu.RLock()
	resolve := e.trackResolver
	e.mu.RUnlock()
	if resolve != nil {
		return resolve(ctx, uris)
	}
	return e.fetchTrackMetadataFrom(ctx, sp, uris)
}

// FetchTrackMetadata performs raw provider reads only, without cache policy.
func (e *Engine) FetchTrackMetadata(ctx context.Context, uris []string) ([]music.Track, error) {
	e.mu.RLock()
	s := e.session
	closed := e.closed
	e.mu.RUnlock()
	if closed || s == nil {
		return nil, errNotConnected
	}
	return e.fetchTrackMetadataFrom(ctx, s.Spclient(), uris)
}

func (e *Engine) fetchTrackMetadataFrom(ctx context.Context, sp *spclient.Spclient, uris []string) ([]music.Track, error) {
	return FetchTrackMetadataFrom(ctx, sp, uris)
}

// FetchTrackMetadataFrom performs raw provider reads without a cache or engine session.
func FetchTrackMetadataFrom(ctx context.Context, sp TrackMetadataProvider, uris []string) ([]music.Track, error) {
	unique := make([]string, 0, len(uris))
	seen := make(map[string]bool, len(uris))
	for _, uri := range uris {
		if !music.ValidSpotifyURI(uri, "track") {
			return nil, fmt.Errorf("invalid Spotify track URI: %q", uri)
		}
		if !seen[uri] {
			seen[uri] = true
			unique = append(unique, uri)
		}
	}
	if len(unique) > 1000 {
		return nil, errors.New("track metadata exceeds 1000-track limit")
	}
	if len(unique) > 0 && sp == nil {
		return nil, errors.New("track metadata: no provider")
	}
	resolved := make(map[string]music.Track, len(unique))
	for start := 0; start < len(unique); start += 50 {
		end := min(start+50, len(unique))
		req := &ext.BatchedEntityRequest{}
		for _, uri := range unique[start:end] {
			req.EntityRequest = append(req.EntityRequest, &ext.EntityRequest{EntityUri: uri, Query: []*ext.ExtensionQuery{{ExtensionKind: ext.ExtensionKind_TRACK_V4}}})
		}
		response, err := sp.ExtendedMetadata(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("resolve track metadata: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch, err := DecodeTrackMetadataBatch(unique[start:end], response)
		if err != nil {
			return nil, err
		}
		for uri, track := range batch {
			resolved[uri] = track
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tracks := make([]music.Track, 0, len(uris))
	for _, uri := range uris {
		tracks = append(tracks, music.CloneTrack(resolved[uri]))
	}
	return tracks, nil
}
