package service

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func (s *Service) getOtherResource(caller context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	id, err := s.validateEntityQuery(kind, id, q)
	if err != nil {
		return music.Result{}, err
	}
	ctx, release, err := s.metadataReadContext(caller)
	if err != nil {
		return music.Result{}, err
	}
	defer release()
	s.mu.Lock()
	account := s.account
	s.mu.Unlock()
	if account != "" && !s.cacheIdentity(account) {
		return music.Result{}, ErrLibraryNotConnected
	}
	result, resultErr := s.getOtherResourceForAccount(ctx, account, kind, id, q)
	if kind == music.PLAYLIST && resultErr == nil && account != "" && s.cacheIdentity(account) {
		s.prepareArtworkForResult(result, q)
	}
	if kind == music.COLLECTION && id == savedEntityKind && account != "" && resultErr == nil && s.cacheIdentity(account) {
		status, statusErr := s.LibraryRequestStatus(ctx)
		if statusErr == nil && status.LocalCooldown && (result.State.RefreshProblem == nil || result.State.RefreshProblem.HTTPStatus == 0) {
			result.State.RefreshProblem = &music.Problem{Status: statusRefreshUnavailable, Category: componentProvider, Provenance: operationSavedLibrary,
				Operation: status.Operation, HTTPStatus: status.HTTPStatus, RetryAt: status.RetryAt, FromCooldown: true}
		}
	}
	if account != "" && !s.cacheIdentity(account) {
		return music.Result{}, ErrLibraryNotConnected
	}
	return result, resultErr
}

func (s *Service) getOtherResourceForAccount(ctx context.Context, account string, kind music.Kind, id string, q music.Query) (music.Result, error) {
	var result music.Result
	var err error
	if kind == music.COLLECTION && id == "last-played" {
		if q.Offset != 0 || q.Parts & ^music.Metadata != 0 {
			return music.Result{}, errors.New("invalid last-played query")
		}
		return s.getPlaybackSelection(ctx, account)
	}
	// A deliberate saved refresh can request the native index even while its local TTL is fresh.
	if kind == music.COLLECTION && id == savedEntityKind && q.Policy == music.Revalidate && account != "" {
		s.RetrySavedCollections()
		// A deliberate refresh may request the native index even while its local TTL is fresh.
		// The saved collection gate remains authoritative for provider requests.
		if s.requestCooldown(ctx, account, s.libraryNamespace()+":saved", "artists") == nil &&
			s.requestCooldown(ctx, account, s.libraryNamespace()+":saved", "albums") == nil {
			s.discover(account)
		}
	}
	if kind == music.COLLECTION && id == music.CatalogSearchID {
		return s.getCatalogSearch(ctx, account, q)
	}
	if account != "" {
		if r, ok := s.tryResult(account, kind, id, q); ok {
			return r, nil
		}
	}
	if kind == music.COLLECTION && id == operationSearch {
		return s.localSearch(ctx, account, id, q)
	}
	if kind == music.COLLECTION {
		return s.savedCollectionResult(ctx, account, id, q)
	}
	if account == "" {
		return result, ErrLibraryNotConnected
	}
	switch kind {
	case music.ARTIST:
		result, err = s.resolveArtistDetails(ctx, account, id, q)
		if err != nil || q.Parts&music.ArtistAlbumsPart == 0 {
			if err != nil {
				return music.Result{}, err
			}
			return result, nil
		}
	case music.PLAYLIST:
		result, err = s.resolvePlaylistDetails(ctx, account, id, q)
		if err != nil || result.State.State == music.Partial {
			if err != nil {
				return music.Result{}, err
			}
			return result, nil
		}
	}
	return s.rememberEntityDetails(account, kind, id, q, result)
}

// resolveArtistDetails assembles saved artist metadata and requested album coverage.
func (s *Service) resolveArtistDetails(ctx context.Context, account, id string, q music.Query) (music.Result, error) {
	var result music.Result
	artist := music.Artist{URI: id}
	items, _, e := s.store.SavedCatalog(ctx, account, "artists")
	if e != nil {
		return result, e
	}
	for _, item := range items {
		if item.ID == id {
			artist.Name, artist.ImageURL = item.Name, item.ImageURL
			break
		}
	}
	result.Value = music.ArtistDetails{Artist: artist}
	result.State = music.ReadState{Layer: music.Local, State: music.Ready, Parts: music.Metadata}
	if q.Parts&music.ArtistAlbumsPart == 0 {
		return result, nil
	}
	var page music.AlbumPage
	if q.Policy == music.LocalOnly {
		var found bool
		page, found, e = s.readCachedArtistAlbumPage(ctx, id, q.Offset)
		if e == nil && !found {
			return result, library.ErrNotFound
		}
	} else {
		page, e = s.resolveArtistAlbumPage(ctx, id, q.Offset, q.Policy == music.Revalidate)
	}
	if e != nil && page.ArtistURI == "" {
		return result, e
	}
	result.Value = music.ArtistDetails{Artist: artist, Albums: page}
	result.State.Layer = page.RetrievedFrom
	if result.State.Layer == "" {
		result.State.Layer = music.Local // Legacy page producers have no provenance carrier.
	}
	result.State.VerifiedAt = page.CheckedAt
	result.State.Parts |= music.ArtistAlbumsPart
	if e != nil {
		result.State.State = music.Stale
		_, retry, found, stateErr := s.store.RequestState(ctx, account, s.libraryNamespace()+":artist-albums", id)
		if stateErr != nil {
			return music.Result{}, stateErr
		}
		if !found {
			retry = time.Time{}
		}
		result.State.RefreshProblem = albumRefreshProblem(e, retry)
	}
	return result, nil
}

// resolvePlaylistDetails assembles local or provider playlist coverage.
func (s *Service) resolvePlaylistDetails(ctx context.Context, account, id string, q music.Query) (music.Result, error) {
	var result music.Result
	if q.Policy == music.LocalOnly {
		p, e := s.store.Get(ctx, account, id)
		if errors.Is(e, library.ErrNotFound) && q.Parts&music.Tracks == 0 {
			catalog, _, catalogErr := s.store.Catalog(ctx, account)
			if catalogErr != nil {
				return result, catalogErr
			}
			for _, entry := range catalog {
				if entry.ID == id {
					result.Value = music.PlaylistDetails{Playlist: entry}
					result.State = music.ReadState{Layer: music.Local, State: music.Partial, Parts: music.Metadata}
					return result, nil
				}
			}
		}
		if e != nil {
			return result, e
		}
		p.Tracks, e = s.projectLocalTracks(ctx, account, p.Tracks)
		if e != nil {
			return result, e
		}
		if p.ImageURL == "" {
			for _, track := range p.Tracks {
				if validAlbumImage(track.ImageURL) {
					p.ImageURL = track.ImageURL
					break
				}
			}
		}
		result.Value = music.PlaylistDetails{Playlist: p}
		result.State = music.ReadState{Layer: music.Local, State: music.Ready, VerifiedAt: p.FetchedAt, Parts: music.Metadata | music.Tracks}
		if !p.NextCheck.IsZero() && !time.Now().Before(p.NextCheck) {
			result.State.State = music.Stale
		}
	} else {
		p, e := s.resolveContext(ctx, id, q.Policy == music.Revalidate)
		if e != nil {
			return result, e
		}
		p.Tracks, e = s.projectLocalTracks(ctx, account, p.Tracks)
		if e != nil {
			return result, e
		}
		if p.ImageURL == "" {
			for _, track := range p.Tracks {
				if validAlbumImage(track.ImageURL) {
					p.ImageURL = track.ImageURL
					break
				}
			}
		}
		result.Value = music.PlaylistDetails{Playlist: p}
		result.State = music.ReadState{Layer: music.Provider, State: music.Ready, VerifiedAt: p.FetchedAt, Parts: music.Metadata | music.Tracks}
		if p.Cached {
			result.State.Layer = music.Local
		}
		if p.RefreshError != "" {
			result.State.State = music.Stale
			s.mu.Lock()
			coord := s.coordinator
			s.mu.Unlock()
			var failure error
			var retry time.Time
			if coord != nil {
				retry, failure = coord.Failure(id)
			}
			result.State.RefreshProblem = albumRefreshProblem(failure, retry)
		}
	}
	return result, nil
}

// validateEntityQuery canonicalizes entity identity and validates collection scope.
func (s *Service) validateEntityQuery(kind music.Kind, id string, q music.Query) (string, error) {
	if kind == music.COLLECTION && id == music.CatalogSearchID {
		if q.Policy > music.Revalidate || q.Parts & ^music.Metadata != 0 {
			return "", music.ErrCatalogQueryInvalid
		}
		_, err := music.ParseCatalogQuery(q.Search, q.Offset)
		return id, err
	}
	if q.Policy > music.Revalidate || q.Offset < 0 || q.Parts & ^(music.Metadata|music.Tracks|music.ArtistAlbumsPart) != 0 {
		return "", errors.New("invalid entity query")
	}
	if kind != music.COLLECTION {
		if q.Search != "" {
			return "", errors.New("invalid entity query")
		}
		ref, e := s.identify(kind, id)
		if e != nil {
			return "", e
		}
		id = ref.ID
	} else if id != savedEntityKind && id != operationSearch && id != "last-played" {
		return "", music.ErrInvalidRef
	}
	if kind == music.COLLECTION && id == operationSearch {
		if q.Policy != music.LocalOnly || q.Parts & ^music.Metadata != 0 || q.Offset != 0 || !utf8.ValidString(q.Search) || len(q.Search) > 512 {
			return "", errors.New("invalid local search query")
		}
	} else if q.Search != "" {
		return "", errors.New("invalid entity query")
	}
	return id, nil
}

// rememberEntityDetails sets refresh state and memoizes complete entity results.
func (s *Service) rememberEntityDetails(account string, kind music.Kind, id string, q music.Query, result music.Result) (music.Result, error) {
	if result.Value != nil {
		if kind == music.ARTIST && q.Parts&music.ArtistAlbumsPart != 0 {
			if result.State.State == music.Ready && q.Offset == 0 && q.Policy == music.Revalidate {
				s.invalidateResult(account, kind, id)
			}
			if result.State.State == music.Stale && result.State.RefreshProblem != nil {
				result.State.NextCheck = result.State.RefreshProblem.RetryAt
			}
			if result.State.State == music.Ready {
				result.State.NextCheck = result.State.VerifiedAt.Add(24 * time.Hour)
			}
		}
		if kind == music.PLAYLIST {
			playlist, ok := result.Value.(music.PlaylistDetails)
			if !ok {
				return music.Result{}, music.ErrUnsupported
			}
			result.State.NextCheck = playlist.Playlist.NextCheck
			if playlist.Playlist.Status == statusRefreshing {
				result.State.State = music.Pending
				s.mu.Lock()
				coord := s.coordinator
				s.mu.Unlock()
				if coord != nil {
					result.Updated = coord.Updated(id)
				}
			}
		}
		s.rememberResult(account, kind, id, q, result)
	}
	return result, nil
}
