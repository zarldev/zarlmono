package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// Deprecated: use Get with COLLECTION "saved".
func (s *Service) Library(ctx context.Context) ([]music.Playlist, error) {
	r, err := s.Get(ctx, music.COLLECTION, savedEntityKind, music.Query{Parts: music.Metadata | music.Tracks})
	if err != nil {
		return nil, err
	}
	v, ok := r.Value.(music.CollectionDetails)
	if !ok {
		return nil, ErrLibraryNotConnected
	}
	if p := v.PlaylistProblem; p != nil {
		switch p.Category {
		case statusDisconnected:
			return v.Playlists, ErrLibraryNotConnected
		case "pending":
			return v.Playlists, ErrLibraryLoading
		default:
			return v.Playlists, errors.New("saved playlists unavailable")
		}
	}
	return v.Playlists, nil
}

// Deprecated: use Get with the parsed entity kind and canonical identifier.
func (s *Service) Open(ctx context.Context, input string, force bool) (music.Playlist, error) {
	uri, err := CanonicalURI(input)
	if err != nil {
		return music.Playlist{}, err
	}
	kind := music.Kind(strings.Split(uri, ":")[1])
	policy := music.PreferLocal
	if force {
		policy = music.Revalidate
	}
	parts := music.Metadata | music.Tracks
	if kind == music.TRACK {
		parts = music.Metadata
	}
	r, err := s.Get(ctx, kind, uri, music.Query{Policy: policy, Parts: parts})
	if err != nil {
		return music.Playlist{}, err
	}
	switch v := r.Value.(type) {
	case music.PlaylistDetails:
		return v.Playlist, nil
	case music.Album:
		return music.Playlist{ID: v.ID, Name: v.Name, Label: v.Label, Released: v.Released, ImageURL: v.ImageURL, Tracks: v.Tracks, Cached: r.State.Layer != music.Provider}, nil
	case music.TrackDetails:
		return music.Playlist{ID: uri, Name: v.Track.Title, Tracks: []music.Track{v.Track}, Cached: r.State.Layer != music.Provider}, nil
	}
	return music.Playlist{}, music.ErrUnsupported
}

// Deprecated: use Get with COLLECTION "search" and LocalOnly policy.
func (s *Service) Search(ctx context.Context, query string) ([]music.Track, error) {
	r, err := s.Get(ctx, music.COLLECTION, operationSearch, music.Query{Policy: music.LocalOnly, Parts: music.Metadata, Search: query})
	if err != nil {
		return nil, err
	}
	v, ok := r.Value.(music.CollectionDetails)
	if !ok {
		return nil, music.ErrUnsupported
	}
	return v.Tracks, nil
}

// Deprecated: use Get with COLLECTION "saved".
func (s *Service) SavedCollections(ctx context.Context) (music.Collections, error) {
	r, err := s.Get(ctx, music.COLLECTION, savedEntityKind, music.Query{Parts: music.Metadata | music.Tracks})
	if err != nil {
		return music.Collections{}, err
	}
	v, ok := r.Value.(music.CollectionDetails)
	if !ok || r.State.State == music.Unavailable && (r.State.RefreshProblem == nil || r.State.RefreshProblem.Category == statusDisconnected) {
		return music.Collections{}, ErrLibraryNotConnected
	}
	return v.Collections, nil
}

// Deprecated: use Get with ARTIST and ArtistAlbumsPart.
func (s *Service) ArtistAlbumPage(ctx context.Context, artist string, offset int, refresh bool) (music.AlbumPage, error) {
	policy := music.PreferLocal
	if refresh {
		policy = music.Revalidate
	}
	r, err := s.Get(ctx, music.ARTIST, artist, music.Query{Policy: policy, Parts: music.Metadata | music.ArtistAlbumsPart, Offset: offset})
	if err != nil {
		return music.AlbumPage{}, err
	}
	v, ok := r.Value.(music.ArtistDetails)
	if !ok {
		return music.AlbumPage{}, music.ErrUnsupported
	}
	if p := r.State.RefreshProblem; p != nil {
		if p.HTTPStatus != 0 {
			retry := time.Until(p.RetryAt)
			if p.RetryAt.IsZero() || retry < 0 {
				retry = 0
			}
			return v.Albums, &music.ProviderHTTPError{Status: p.HTTPStatus, RetryAt: p.RetryAt, RetryAfter: retry, RetryAfterPresent: p.RetryAfterPresent, FromCooldown: p.FromCooldown, Operation: p.Operation}
		}
		return v.Albums, music.ProblemError{Problem: *p}
	}
	return v.Albums, nil
}

// Deprecated: use Get with ARTIST, ArtistAlbumsPart and LocalOnly policy.
func (s *Service) CachedArtistAlbumPage(ctx context.Context, artist string, offset int) (music.AlbumPage, bool, error) {
	r, err := s.Get(ctx, music.ARTIST, artist, music.Query{Policy: music.LocalOnly, Parts: music.Metadata | music.ArtistAlbumsPart, Offset: offset})
	if errors.Is(err, library.ErrNotFound) {
		return music.AlbumPage{}, false, nil
	}
	if err != nil {
		return music.AlbumPage{}, false, err
	}
	v, ok := r.Value.(music.ArtistDetails)
	if !ok {
		return music.AlbumPage{}, false, music.ErrUnsupported
	}
	page := v.Albums
	return page, page.ArtistURI != "", nil
}
