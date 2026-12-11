package service

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/assets"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// ConfigureArtwork sets disk bounds without opening the network or creating files.
// Configure before the first artwork Get; repeated configuration is rejected.
func (s *Service) ConfigureArtwork(policy music.ArtworkPolicy, dir string) error {
	return s.ConfigureArtworkWithTransport(policy, dir, nil)
}

// ConfigureArtworkWithTransport sets artwork storage and the borrowed HTTP
// transport used for image retrieval. A nil transport uses the HTTP default.
// Configure before the first artwork Get; repeated configuration is rejected.
func (s *Service) ConfigureArtworkWithTransport(policy music.ArtworkPolicy, dir string, transport http.RoundTripper) error {
	s.artMu.Lock()
	defer s.artMu.Unlock()
	if s.ctx.Err() != nil {
		return context.Canceled
	}
	if s.artStore != nil {
		return errors.New("artwork store already configured")
	}
	if dir == "" {
		dir = s.dir
	}
	store, err := assets.NewWithConfig(s.ctx, dir, policy, transport, assets.Config{Operations: s.operations, OperationNamespace: "assets"})
	if err != nil {
		return err
	}
	s.artStore = store
	return nil
}
func (s *Service) getArtwork(caller context.Context, id string, q music.Query) (music.Result, error) {
	var result music.Result
	if q.Policy > music.Revalidate || q.Offset != 0 || q.Parts & ^music.ArtworkPart != 0 || q.Search != "" {
		return result, errors.New("invalid artwork query")
	}
	if local, ok := s.engine.(music.LocalArtworkProvider); ok {
		ctx, release, err := s.metadataReadContext(caller)
		if err != nil {
			return result, err
		}
		defer release()
		asset, found, err := local.LocalArtwork(ctx, id)
		if err != nil {
			return result, err
		}
		if found {
			return music.Result{Value: asset, State: music.ReadState{Layer: music.Memory, State: music.Ready, VerifiedAt: time.Now()}}, nil
		}
	}
	ref, err := (music.Ref{Kind: music.ARTWORK, ID: id}).Canonical()
	if err != nil {
		return result, err
	}
	if !assets.ValidURL(ref.ID) {
		return result, music.ErrInvalidRef
	}
	ctx, release, err := s.metadataReadContext(caller)
	if err != nil {
		return result, err
	}
	defer release()
	s.artMu.Lock()
	if s.artStore == nil && s.ctx.Err() == nil {
		s.artStore, err = assets.NewWithConfig(s.ctx, s.dir, music.ArtworkPolicy{}, nil, assets.Config{Operations: s.operations, OperationNamespace: "assets"})
	}
	store := s.artStore
	s.artMu.Unlock()
	if err != nil {
		return result, err
	}
	if store == nil {
		return result, context.Canceled
	}
	art, layer, at, err := store.Get(ctx, ref.ID, q.Policy == music.LocalOnly)
	if err != nil && (!errors.Is(err, assets.ErrPersist) || len(art.PNG) == 0 || art.Width <= 0 || art.Height <= 0) {
		if q.Policy == music.LocalOnly && os.IsNotExist(err) {
			return result, os.ErrNotExist
		}
		return result, err
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	state := music.ReadState{Layer: layer, State: music.Ready, VerifiedAt: at}
	if err != nil {
		state.RefreshProblem = &music.Problem{Category: "local-storage", Status: "artwork available; local cache write failed", Provenance: componentArtwork}
	}
	return music.Result{Value: art, State: state}, nil
}

// prepareArtworkForResult admits only complete, explicitly requested track lists.
func (s *Service) prepareArtworkForResult(result music.Result, q music.Query) {
	if q.Policy == music.LocalOnly || q.Parts&music.Tracks == 0 || result.State.Parts&music.Tracks == 0 || (result.State.State != music.Ready && result.State.State != music.Stale) {
		return
	}
	var tracks []music.Track
	switch v := result.Value.(type) {
	case music.Album:
		tracks = v.Tracks
	case music.PlaylistDetails:
		tracks = v.Playlist.Tracks
	default:
		return
	}
	if len(tracks) == 0 {
		return
	}
	seen := make(map[string]bool, len(tracks)+1)
	refs := make([]music.Ref, 0, len(tracks)+1)
	add := func(url string) {
		if assets.ValidURL(url) && !seen[url] {
			seen[url] = true
			refs = append(refs, music.Ref{Kind: music.ARTWORK, ID: url})
		}
	}
	switch v := result.Value.(type) {
	case music.Album:
		add(v.ImageURL)
	case music.PlaylistDetails:
		add(v.Playlist.ImageURL)
	}
	for _, track := range tracks {
		add(track.ImageURL)
	}
	if len(refs) > 0 {
		s.PrefetchArtwork(refs)
	}
}

// PrefetchArtwork queues valid public CDN references without a view-owned worker.
func (s *Service) PrefetchArtwork(refs []music.Ref) {
	s.artMu.Lock()
	store := s.artStore
	s.artMu.Unlock()
	if store == nil {
		return
	}
	seen := make(map[string]bool, len(refs))
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		if ref.Kind == music.ARTWORK && assets.ValidURL(ref.ID) && !seen[ref.ID] {
			seen[ref.ID] = true
			ids = append(ids, ref.ID)
		}
	}
	if len(ids) > 0 {
		store.BatchPrefetch(ids)
	}
}
