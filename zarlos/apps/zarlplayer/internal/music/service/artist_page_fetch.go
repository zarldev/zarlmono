package service

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

// fetchArtistAlbumPage is the admitted provider operation: validate before persisting
// and record retry state while the operation still owns its context.
func (s *Service) fetchArtistAlbumPage(jobCtx context.Context, provider artistAlbumPageAccess, account, artistURI string, offset int, refresh bool, checked time.Time, fetched *atomic.Bool) error {
	if !s.providerIdentity(account) {
		return ErrLibraryNotConnected
	}
	needed, err := s.artistPageRequestStillNeeded(jobCtx, account, artistURI, offset, refresh, checked)
	if err != nil || !needed {
		return err
	}
	if err := s.requestCooldown(jobCtx, account, s.libraryNamespace()+":artist-albums", artistURI); err != nil {
		return err
	}
	page, err := provider.DiscoverArtistAlbumPage(jobCtx, account, artistURI, offset)
	if err == nil {
		if page.ArtistURI != artistURI || page.Scope != artistReleasesScope || page.Offset != offset || len(page.Albums) > 10 || (page.Complete && page.NextOffset != -1) || (!page.Complete && (offset >= 990 || page.NextOffset != offset+10)) {
			err = errors.New("invalid artist album page response")
		} else if !s.providerIdentity(account) {
			err = ErrLibraryNotConnected
		} else if err = jobCtx.Err(); err == nil {
			page.CheckedAt = time.Now().UTC()
			err = s.store.PutArtistPage(jobCtx, account, page)
			if err == nil {
				err = s.store.ClearRequestState(jobCtx, account, s.libraryNamespace()+":artist-albums", artistURI)
			}
		}
		if err == nil {
			fetched.Store(true)
		}
	}
	if err != nil && jobCtx.Err() == nil {
		if recordErr := s.recordRequestFailure(account, s.libraryNamespace()+":artist-albums", artistURI, err); recordErr != nil {
			err = errors.Join(err, recordErr)
		}
	}
	return err
}
