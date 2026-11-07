package service

import (
	"context"
	"fmt"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// CachedArtistAlbumPage reads only durable snapshots. Staleness and provider
// cooldowns do not suppress a locally available, explicitly stamped result.
func (s *Service) readCachedArtistAlbumPage(caller context.Context, artistURI string, offset int) (music.AlbumPage, bool, error) {
	if !validArtistURI(artistURI) || offset < 0 || offset > 990 || offset%10 != 0 {
		return music.AlbumPage{}, false, music.ErrLibraryAuthorizationConfig
	}
	ctx, release, err := s.metadataReadContext(caller)
	if err != nil {
		return music.AlbumPage{}, false, err
	}
	defer release()
	s.mu.Lock()
	account := s.account
	s.mu.Unlock()
	if !s.cacheIdentity(account) {
		return music.AlbumPage{}, false, ErrLibraryNotConnected
	}
	result, found, resultErr := s.readCachedArtistAlbumPageForAccount(ctx, account, artistURI, offset)
	if !s.cacheIdentity(account) {
		return music.AlbumPage{}, false, ErrLibraryNotConnected
	}
	return result, found, resultErr
}

func (s *Service) readCachedArtistAlbumPageForAccount(ctx context.Context, account, artistURI string, offset int) (music.AlbumPage, bool, error) {
	var result music.AlbumPage
	var found bool
	full, checked, complete, err := s.store.ArtistCatalog(ctx, account, artistURI)
	if err != nil {
		return music.AlbumPage{}, false, fmt.Errorf("read artist catalog: %w", err)
	}
	if complete {
		result = artistFullPage(full, artistURI, offset, checked)
		found = true
	}
	page, pageFound, err := s.store.GetArtistPage(ctx, account, artistURI, offset)
	if err != nil {
		return music.AlbumPage{}, false, fmt.Errorf("read artist page: %w", err)
	}
	if pageFound && (!found || page.CheckedAt.After(result.CheckedAt)) {
		result, found = copyAlbumPage(artistCachedPage(page, artistURI)), true
	}
	if found && result.Albums == nil {
		result.Albums = []music.SavedItem{}
	}
	if err := ctx.Err(); err != nil {
		return music.AlbumPage{}, false, err
	}
	if found && result.Scope == legacyArtistFallbackScope {
		return result, true, errLegacyArtistPage
	}
	return result, found, nil
}
